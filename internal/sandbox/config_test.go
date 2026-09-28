package sandbox

import (
	"strings"
	"testing"

	"github.com/docker/go-units"

	"rce/internal/judge/languages"
)

func TestBuildContainerConfig_RunStep(t *testing.T) {
	cfg := buildContainerConfig(languages.Go, languages.Go.RunCmd, true, "1234:1234")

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
	if cfg.User != "1234:1234" {
		t.Fatalf("expected explicit non-root user, got %q", cfg.User)
	}
	if !contains(cfg.Env, "HOME=/tmp") || !contains(cfg.Env, "GOCACHE=/tmp/go-build") {
		t.Fatalf("expected writable non-root cache environment, got %#v", cfg.Env)
	}
}

func TestBuildContainerConfig_CompileStepNoStdin(t *testing.T) {
	cfg := buildContainerConfig(languages.Go, languages.Go.CompileCmd, false, "1234:1234")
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
	if hc.Init == nil || !*hc.Init {
		t.Fatalf("expected container init enabled for child reaping")
	}
	if hc.LogConfig.Type != "local" || hc.LogConfig.Config["max-size"] != "2m" || hc.LogConfig.Config["max-file"] != "1" ||
		hc.LogConfig.Config["compress"] != "false" {
		t.Fatalf("expected bounded local log driver, got %+v", hc.LogConfig)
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
	if hc.Resources.PidsLimit == nil || *hc.Resources.PidsLimit != hostPidLimit {
		t.Fatalf("expected PidsLimit=%d", hostPidLimit)
	}
	var nproc bool
	for _, u := range hc.Resources.Ulimits {
		nproc = nproc || (u.Name == "nproc" && u.Soft == procLimit && u.Hard == procLimit)
	}
	if !nproc {
		t.Fatalf("expected nproc ulimit %d (fork-bomb defence), got %+v", procLimit, hc.Resources.Ulimits)
	}
	assertUlimit(t, hc.Resources.Ulimits, "core", 0, 0)
	assertUlimit(t, hc.Resources.Ulimits, "fsize", maxFileBytes, maxFileBytes)
	for _, k := range []string{"/tmp"} {
		if _, ok := hc.Tmpfs[k]; !ok {
			t.Fatalf("expected tmpfs mount for %q", k)
		}
	}
	if !strings.Contains(hc.Tmpfs["/tmp"], "mode=1777") {
		t.Fatalf("expected /tmp mode=1777 for non-root processes, got %q", hc.Tmpfs["/tmp"])
	}
	if !strings.Contains(hc.Tmpfs["/tmp"], "noexec") {
		t.Fatalf("expected noexec /tmp, got %q", hc.Tmpfs["/tmp"])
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

func assertUlimit(t *testing.T, limits []*units.Ulimit, name string, soft, hard int64) {
	t.Helper()
	for _, limit := range limits {
		if limit.Name == name {
			if limit.Soft != soft || limit.Hard != hard {
				t.Fatalf("ulimit %s = %d/%d, want %d/%d", name, limit.Soft, limit.Hard, soft, hard)
			}
			return
		}
	}
	t.Fatalf("missing ulimit %s", name)
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}
