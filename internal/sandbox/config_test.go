package sandbox

import (
	"strings"
	"testing"

	"rce/internal/judge/languages"
)

func TestBuildContainerConfig_RunStep(t *testing.T) {
	cfg := buildContainerConfig(languages.Go, languages.Go.RunCmd, true)

	if cfg.Image != languages.Go.Image {
		t.Fatalf("expected image %q, got %q", languages.Go.Image, cfg.Image)
	}
	if cfg.WorkingDir != srcDirGuest {
		t.Fatalf("expected working dir %q, got %q", srcDirGuest, cfg.WorkingDir)
	}
	if !cfg.NetworkDisabled {
		t.Fatalf("expected network disabled")
	}
	if !cfg.OpenStdin || !cfg.StdinOnce {
		t.Fatalf("expected stdin enabled and StdinOnce true for a run step")
	}
}

func TestBuildContainerConfig_CompileStepNoStdin(t *testing.T) {
	cfg := buildContainerConfig(languages.Go, languages.Go.CompileCmd, false)
	if cfg.OpenStdin || cfg.StdinOnce {
		t.Fatalf("compile step should not open stdin")
	}
	if !strings.Contains(strings.Join(cfg.Cmd, " "), "go build") {
		t.Fatalf("expected go build command, got %#v", cfg.Cmd)
	}
}

func TestBuildHostConfig_SecurityAndMounts(t *testing.T) {
	src := "/tmp/job/src"
	build := "/tmp/job/build"
	hc := buildHostConfig(src, build, false, 256)

	if hc.Runtime != "runsc" {
		t.Fatalf("expected runtime runsc, got %q", hc.Runtime)
	}
	if !hc.ReadonlyRootfs {
		t.Fatalf("expected readonly rootfs")
	}
	if hc.Privileged {
		t.Fatalf("expected privileged false")
	}
	if hc.AutoRemove {
		t.Fatalf("expected AutoRemove false (we remove explicitly)")
	}
	if len(hc.CapDrop) != 1 || hc.CapDrop[0] != "ALL" {
		t.Fatalf("expected all capabilities dropped, got %#v", hc.CapDrop)
	}

	// Source mounted read-only, build mounted read-only at run time.
	wantSrc := src + ":" + srcDirGuest + ":ro"
	wantBuild := build + ":" + buildDirGuest + ":ro"
	if !contains(hc.Binds, wantSrc) {
		t.Fatalf("expected source bind %q, got %#v", wantSrc, hc.Binds)
	}
	if !contains(hc.Binds, wantBuild) {
		t.Fatalf("expected build bind %q, got %#v", wantBuild, hc.Binds)
	}

	mem := int64(256 * 1024 * 1024)
	if hc.Resources.Memory != mem || hc.Resources.MemorySwap != mem {
		t.Fatalf("expected memory and swap %d, got mem=%d swap=%d", mem, hc.Resources.Memory, hc.Resources.MemorySwap)
	}
	if hc.Resources.NanoCPUs != nanoCPUs {
		t.Fatalf("expected NanoCPUs=%d, got %d", int64(nanoCPUs), hc.Resources.NanoCPUs)
	}
	if hc.Resources.PidsLimit == nil || *hc.Resources.PidsLimit != pidLimit {
		t.Fatalf("expected PidsLimit=%d", pidLimit)
	}
	for _, k := range []string{"/tmp", "/root/.cache", "/go/pkg"} {
		if _, ok := hc.Tmpfs[k]; !ok {
			t.Fatalf("expected tmpfs mount for %q", k)
		}
	}
}

func TestBuildHostConfig_WritableBuildAndUnlimitedMemForCompile(t *testing.T) {
	hc := buildHostConfig("/s", "/b", true, 0)
	if !contains(hc.Binds, "/b:"+buildDirGuest+":rw") {
		t.Fatalf("expected writable build bind, got %#v", hc.Binds)
	}
	if hc.Resources.Memory != 0 || hc.Resources.MemorySwap != 0 {
		t.Fatalf("expected unlimited memory for compile (0), got mem=%d swap=%d", hc.Resources.Memory, hc.Resources.MemorySwap)
	}
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}
