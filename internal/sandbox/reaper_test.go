package sandbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"rce/internal/judge/languages"
)

func TestBuildContainerConfig_LabelsSandbox(t *testing.T) {
	cfg := buildContainerConfig(languages.Go, languages.Go.RunCmd, false, "1000:1000")
	if cfg.Labels[sandboxLabel] != "true" {
		t.Fatalf("labels = %v; sandbox containers must be labelled for orphan reaping", cfg.Labels)
	}
}

func TestOrphans_OnlyOldLabelledContainers(t *testing.T) {
	now := time.Now()
	cutoff := now.Add(-MaxContainerLifetime)
	items := []container.Summary{
		{ID: "old", Created: now.Add(-time.Hour).Unix(), Labels: map[string]string{sandboxLabel: "true"}},
		{ID: "young", Created: now.Unix(), Labels: map[string]string{sandboxLabel: "true"}},
		{ID: "foreign", Created: now.Add(-time.Hour).Unix(), Labels: map[string]string{"app": "postgres"}},
	}
	got := orphans(items, cutoff)
	if len(got) != 1 || got[0] != "old" {
		t.Fatalf("orphans = %v, want [old]", got)
	}
}

func TestReapWorkspacesIn(t *testing.T) {
	root := t.TempDir()
	old, fresh := filepath.Join(root, "old"), filepath.Join(root, "fresh")
	for _, d := range []string{old, fresh} {
		if err := os.MkdirAll(filepath.Join(d, "src"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}

	n, err := reapWorkspacesIn(root, time.Now().Add(-30*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("removed %d, err %v; want 1", n, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old workspace should be removed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("fresh workspace must be kept")
	}
	if n, err := reapWorkspacesIn(filepath.Join(root, "missing"), time.Now()); n != 0 || err != nil {
		t.Fatalf("missing root: n=%d err=%v", n, err)
	}
}
