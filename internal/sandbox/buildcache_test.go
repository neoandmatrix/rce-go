package sandbox

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/moby/moby/api/types/container"
)

func TestSetEnvReplacesExistingKey(t *testing.T) {
	cfg := &container.Config{Env: []string{"HOME=/tmp", "GOCACHE=/tmp/go-build"}}
	setEnv(cfg, "GOCACHE", "/rce/cache")
	setEnv(cfg, "NEW", "1")
	want := []string{"HOME=/tmp", "GOCACHE=/rce/cache", "NEW=1"}
	if len(cfg.Env) != len(want) {
		t.Fatalf("env = %v", cfg.Env)
	}
	for i := range want {
		if cfg.Env[i] != want[i] {
			t.Fatalf("env = %v, want %v", cfg.Env, want)
		}
	}
}

func TestPublishDir_ReadOnlyAndIdempotent(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "build", "go-abc")
	mk := func() string {
		src := filepath.Join(t.TempDir(), "cache")
		if err := os.MkdirAll(filepath.Join(src, "00"), 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(src, "00", "obj"), []byte("o"), 0o644)
		os.WriteFile(filepath.Join(src, completeMarker), nil, 0o644)
		return src
	}

	if err := publishDir(mk(), target); err != nil {
		t.Fatalf("publish: %v", err)
	}
	info, err := os.Stat(filepath.Join(target, "00", "obj"))
	if err != nil || info.Mode().Perm() != 0o444 {
		t.Fatalf("published file mode = %v, %v; want read-only", info, err)
	}
	// A second worker publishing the same cache must succeed and leave no
	// staging debris behind.
	if err := publishDir(mk(), target); err != nil {
		t.Fatalf("second publish: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(target))
	if len(entries) != 1 {
		t.Fatalf("cache root has %d entries, want only the cache", len(entries))
	}
	t.Cleanup(func() { makeWritable(root) })
}
