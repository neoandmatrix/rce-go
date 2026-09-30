package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// MaxContainerLifetime is an upper bound on how long any legitimate sandbox
// container exists: a compile is cut off after compileTimeout, a run after its
// time limit (at most 10s) plus dockerGraceTime, and a build-cache warm-up
// after warmCacheTimeout. A labelled container older than this was orphaned by
// a worker that died before removing it. Because the bound holds for every
// worker, any worker on the host may reap any orphan.
const MaxContainerLifetime = warmCacheTimeout + time.Minute

// ReapContainers force-removes sandbox containers older than olderThan. Without
// this, a worker crash leaves user code running indefinitely: the time limit is
// enforced by the worker, not inside the container.
func (e *Executor) ReapContainers(ctx context.Context, olderThan time.Duration) (int, error) {
	list, err := e.client.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", sandboxLabel+"=true"),
	})
	if err != nil {
		return 0, fmt.Errorf("list sandbox containers: %w", err)
	}
	cutoff := time.Now().Add(-olderThan)
	removed := 0
	var errs error
	for _, c := range orphans(list.Items, cutoff) {
		if _, err := e.client.ContainerRemove(ctx, c, client.ContainerRemoveOptions{Force: true}); err != nil {
			errs = errors.Join(errs, fmt.Errorf("remove %s: %w", c, err))
			continue
		}
		removed++
	}
	return removed, errs
}

func orphans(items []container.Summary, cutoff time.Time) []string {
	var ids []string
	for _, c := range items {
		if c.Labels[sandboxLabel] == "true" && time.Unix(c.Created, 0).Before(cutoff) {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// ReapWorkspaces removes job workspaces under the shared jobs directory that
// were created more than olderThan ago. A workspace lives for one whole
// submission, so olderThan must exceed the judge task timeout.
func ReapWorkspaces(olderThan time.Duration) (int, error) {
	return reapWorkspacesIn(jobsRoot(), time.Now().Add(-olderThan))
}

func jobsRoot() string { return filepath.Join(os.TempDir(), "rce-jobs") }

func reapWorkspacesIn(root string, cutoff time.Time) (int, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read jobs directory: %w", err)
	}
	removed := 0
	var errs error
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !entry.IsDir() || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, entry.Name())); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		removed++
	}
	return removed, errs
}
