package docker

import (
	"strings"
	"testing"

	"rce/config"
	"rce/types"
)

func TestContainerConfigBuilder_BuildConfig(t *testing.T) {
	b := NewContainerConfigBuilder(types.SubmissionRequest{
		MemoryLimit: 128,
		TimeLimit:   2,
	}, "/tmp/hostpath")

	cfg := b.BuildConfig()

	if cfg.Image != config.SandboxImage {
		t.Fatalf("expected image %q, got %q", config.SandboxImage, cfg.Image)
	}
	if cfg.WorkingDir != config.WorkingDir {
		t.Fatalf("expected working dir %q, got %q", config.WorkingDir, cfg.WorkingDir)
	}
	if !cfg.NetworkDisabled {
		t.Fatalf("expected network disabled")
	}
	if !cfg.OpenStdin || !cfg.StdinOnce {
		t.Fatalf("expected stdin enabled and StdinOnce true")
	}
	if len(cfg.Cmd) == 0 || !strings.Contains(strings.Join(cfg.Cmd, " "), "go build") {
		t.Fatalf("expected build command, got %#v", cfg.Cmd)
	}
}

func TestContainerConfigBuilder_BuildHostConfig(t *testing.T) {
	hostPath := "/tmp/hostpath"
	b := NewContainerConfigBuilder(types.SubmissionRequest{
		MemoryLimit: 256,
		TimeLimit:   2,
	}, hostPath)

	hc := b.BuildHostConfig()

	if hc.Runtime != "runsc" {
		t.Fatalf("expected runtime runsc, got %q", hc.Runtime)
	}
	if !hc.ReadonlyRootfs {
		t.Fatalf("expected readonly rootfs")
	}
	if hc.Privileged {
		t.Fatalf("expected privileged false")
	}

	// The source is mounted read-only (:ro): the build output goes to the
	// writable /tmp tmpfs, so the workspace itself never needs to be writable.
	wantBind := hostPath + ":" + config.WorkingDir + ":ro"
	found := false
	for _, b := range hc.Binds {
		if b == wantBind {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected bind %q, got %#v", wantBind, hc.Binds)
	}

	mem := int64(256 * 1024 * 1024)
	if hc.Resources.Memory != mem || hc.Resources.MemorySwap != mem {
		t.Fatalf("expected memory and swap %d, got mem=%d swap=%d", mem, hc.Resources.Memory, hc.Resources.MemorySwap)
	}
	if hc.Resources.NanoCPUs != 1e9 {
		t.Fatalf("expected NanoCPUs=1e9, got %d", hc.Resources.NanoCPUs)
	}

	// ensure key sandbox tmpfs mounts exist
	for _, k := range []string{"/tmp", "/root/.cache", "/go/pkg"} {
		if _, ok := hc.Tmpfs[k]; !ok {
			t.Fatalf("expected tmpfs mount for %q", k)
		}
	}
}
