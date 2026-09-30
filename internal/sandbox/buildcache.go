package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rce/internal/models"
)

const (
	buildCacheGuest = "/rce/cache"
	// warmCacheTimeout bounds building a whole cache (go build std takes
	// about a minute on one CPU), unlike compileTimeout for submissions.
	warmCacheTimeout  = 4 * time.Minute
	completeMarker    = ".rce-complete"
	warmCacheMemoryMB = 1536
)

// InstallBuildCache prepares lang's warm build cache and makes every later
// compile of lang mount it read-only. It is a no-op for languages without a
// WarmCacheCmd.
//
// The cache is built from the image's own toolchain and standard library only,
// never from submission input, so it is trusted. Compiles get it read-only: a
// shared writable cache would let one compromised compile poison the objects
// every other user's program links against.
//
// The directory is keyed by image ID and command, so a new image (e.g. a
// toolchain patch release) gets a fresh cache automatically.
func (e *Executor) InstallBuildCache(ctx context.Context, lang models.Language, cacheDir string) error {
	if len(lang.WarmCacheCmd) == 0 || lang.BuildCacheEnv == "" {
		return nil
	}
	img, err := e.client.ImageInspect(ctx, lang.Image)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", lang.Image, err)
	}
	key := sha256.Sum256([]byte(img.ID + "\x00" + lang.BuildCacheEnv + "\x00" + strings.Join(lang.WarmCacheCmd, "\x00")))
	target := filepath.Join(cacheDir, "build", lang.Name+"-"+hex.EncodeToString(key[:])[:16])
	if _, err := os.Stat(filepath.Join(target, completeMarker)); err == nil {
		e.setBuildCache(lang.Name, target)
		return nil
	}

	// Building all of std runs many compiler processes; give it more memory
	// than a single submission's compile gets.
	warm := lang
	warm.CompileMemoryMB = max(lang.CompileMemoryMB, warmCacheMemoryMB)
	job, err := e.Prepare(ctx, warm, []byte{})
	if err != nil {
		return fmt.Errorf("prepare cache build: %w", err)
	}
	defer job.Close()
	dj := job.(*dockerJob)
	built := filepath.Join(dj.buildDir, "cache")
	res := dj.compile(ctx, lang.WarmCacheCmd, warmCacheTimeout,
		&cacheMount{env: lang.BuildCacheEnv, guest: buildDirGuest + "/cache"})
	if res.SysErr != nil {
		return fmt.Errorf("build cache: %w", res.SysErr)
	}
	if !res.OK {
		return fmt.Errorf("build cache: %s", strings.TrimSpace(res.Stderr))
	}
	if err := os.WriteFile(filepath.Join(built, completeMarker), nil, 0o644); err != nil {
		return fmt.Errorf("mark cache complete: %w", err)
	}
	if err := publishDir(built, target); err != nil {
		return err
	}
	e.setBuildCache(lang.Name, target)
	return nil
}

func (e *Executor) setBuildCache(lang, dir string) {
	if e.buildCaches == nil {
		e.buildCaches = make(map[string]string)
	}
	e.buildCaches[lang] = dir
}

// publishDir moves a finished cache into place atomically. A concurrently
// starting worker may publish the same cache first; that counts as success.
func publishDir(src, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("create cache root: %w", err)
	}
	// Stage next to the target so the final rename never crosses filesystems.
	staging, err := os.MkdirTemp(filepath.Dir(target), ".staging-*")
	if err != nil {
		return fmt.Errorf("stage cache: %w", err)
	}
	defer func() {
		makeWritable(staging) // read-only dirs would otherwise block removal
		os.RemoveAll(staging)
	}()
	staged := filepath.Join(staging, "cache")
	if err := os.Rename(src, staged); err != nil {
		if err := copyTree(src, staged); err != nil {
			return fmt.Errorf("copy cache: %w", err)
		}
	}
	// Readable and traversable by the sandbox identity, read-only to all. The
	// top directory stays writable until after the rename: moving a directory
	// to a new parent needs write permission on it (to update "..").
	if err := filepath.WalkDir(staged, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		mode := os.FileMode(0o444)
		if d.IsDir() {
			mode = 0o555
		}
		if path == staged {
			mode = 0o755
		}
		return os.Chmod(path, mode)
	}); err != nil {
		return fmt.Errorf("secure cache: %w", err)
	}
	if err := os.Rename(staged, target); err != nil {
		if _, statErr := os.Stat(filepath.Join(target, completeMarker)); statErr == nil {
			return nil // another worker published it first
		}
		return fmt.Errorf("publish cache: %w", err)
	}
	if err := os.Chmod(target, 0o555); err != nil {
		return fmt.Errorf("secure cache: %w", err)
	}
	return nil
}

func makeWritable(root string) {
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(path, 0o755)
		}
		return nil
	})
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil // the Go cache holds only regular files
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, in)
		return errors.Join(err, f.Close())
	})
}
