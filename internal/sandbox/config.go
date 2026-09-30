package sandbox

import (
	"fmt"
	"strings"

	units "github.com/docker/go-units"
	"github.com/moby/moby/api/types/container"

	"rce/internal/models"
)

// Guest paths and fixed limits used by every sandbox container.
const (
	srcDirGuest   = "/app"   // read-only mount of the source directory
	buildDirGuest = "/build" // compile output (writable during compile, ro at run)
	// procLimit (RLIMIT_NPROC) is the fork-bomb defence: gVisor enforces it on
	// guest processes and threads, so fork() fails cleanly with EAGAIN. It
	// relies on gVisor's per-sandbox accounting; under runc the limit would be
	// shared by every container running as the same uid. Never run as uid 0,
	// which is exempt.
	procLimit = 128
	// hostPidLimit caps the gVisor sandbox's *host* threads (the pids cgroup
	// does not count guest processes). It is only a backstop: at 40 it made
	// multi-threaded workloads such as `go build` crash the sandbox at random
	// with no diagnostics.
	hostPidLimit = 1024
	nanoCPUs     = 1e9     // 1 CPU
	stackBytes   = 8388608 // 8 MiB stack ulimit
	maxFileBytes = 128 << 20

	// sandboxLabel marks every container this package creates, so orphans left
	// by a crashed worker can be found and removed (see reaper.go).
	sandboxLabel = "rce.sandbox"
)

// buildContainerConfig returns the container.Config for a compile or run step.
// openStdin is true for run steps so the program can read its test input.
func buildContainerConfig(lang models.Language, cmd []string, openStdin bool, user string) *container.Config {
	return &container.Config{
		Image:      lang.Image,
		Cmd:        cmd,
		Labels:     map[string]string{sandboxLabel: "true"},
		WorkingDir: srcDirGuest,
		User:       user,
		Env: []string{
			"HOME=/tmp",
			"TMPDIR=/tmp",
			"GOCACHE=/tmp/go-build",
			"GOPATH=/tmp/go",
		},
		NetworkDisabled: true,
		Tty:             false,
		OpenStdin:       openStdin,
		StdinOnce:       openStdin,
	}
}

// setEnv sets key=value in cfg.Env, replacing an existing entry for key.
func setEnv(cfg *container.Config, key, value string) {
	prefix := key + "="
	for i, kv := range cfg.Env {
		if strings.HasPrefix(kv, prefix) {
			cfg.Env[i] = prefix + value
			return
		}
	}
	cfg.Env = append(cfg.Env, prefix+value)
}

// buildHostConfig returns a hardened HostConfig. The source directory is mounted
// read-only at /app; the build directory is mounted at /build, writable only when
// writableBuild is true (i.e. during compilation). memoryMB <= 0 leaves memory
// unlimited; registered compiled languages always provide an explicit budget.
//
// AutoRemove is intentionally false: we remove containers explicitly after
// reading their exit state, logs, and OOM flag, which would race with AutoRemove.
func buildHostConfig(srcDir, buildDir string, writableBuild bool, memoryMB int64) *container.HostConfig {
	init := true
	buildMode := "ro"
	if writableBuild {
		buildMode = "rw"
	}
	binds := []string{
		fmt.Sprintf("%s:%s:ro", srcDir, srcDirGuest),
		fmt.Sprintf("%s:%s:%s", buildDir, buildDirGuest, buildMode),
	}

	return &container.HostConfig{
		Runtime:        "runsc", // gVisor: the isolation boundary (ADR-0006)
		Binds:          binds,
		Resources:      resourceLimits(memoryMB),
		CapDrop:        []string{"ALL"},
		ReadonlyRootfs: true,
		SecurityOpt:    []string{"no-new-privileges:true"},
		Privileged:     false,
		AutoRemove:     false,
		Init:           &init,
		LogConfig: container.LogConfig{
			Type: "local",
			// The local driver compresses rotated files by default, and Docker
			// rejects compression when max-file is 1 ("compression cannot be
			// enabled when max file count is 1"), failing every container start.
			Config: map[string]string{
				"max-size": "2m",
				"max-file": "1",
				"compress": "false",
			},
		},
		Tmpfs:         tmpfsConfig(),
		MaskedPaths:   maskedPaths(),
		ReadonlyPaths: readonlyPaths(),
	}
}

func resourceLimits(memoryMB int64) container.Resources {
	pl := int64(hostPidLimit)
	res := container.Resources{
		NanoCPUs:  nanoCPUs,
		PidsLimit: &pl,
		Ulimits: []*units.Ulimit{
			{Name: "stack", Soft: stackBytes, Hard: stackBytes},
			{Name: "nofile", Soft: 256, Hard: 512},
			{Name: "nproc", Soft: procLimit, Hard: procLimit},
			{Name: "core", Soft: 0, Hard: 0},
			{Name: "fsize", Soft: maxFileBytes, Hard: maxFileBytes},
		},
	}
	if memoryMB > 0 {
		mem := memoryMB * 1024 * 1024
		res.Memory = mem
		res.MemorySwap = mem // equal to Memory disables swap
	}
	return res
}

func tmpfsConfig() map[string]string {
	return map[string]string{
		"/tmp": "rw,size=64m,mode=1777,noexec,nodev,nosuid",
	}
}

func maskedPaths() []string {
	return []string{
		"/proc/acpi",
		"/proc/kcore",
		"/proc/keys",
		"/proc/latency_stats",
		"/proc/timer_list",
		"/proc/timer_stats",
		"/proc/sched_debug",
		"/proc/scsi",
		"/sys/firmware",
		"/sys/devices/virtual/powercap",
		"/proc/self/environ",
		"/proc/*/environ",
		"/proc/*/cmdline",
	}
}

func readonlyPaths() []string {
	return []string{
		"/proc/asound",
		"/proc/bus",
		"/proc/fs",
		"/proc/irq",
		"/proc/sys",
		"/proc/sysrq-trigger",
		"/etc",
		"/etc/passwd",
		"/etc/shadow",
		"/etc/hosts",
	}
}
