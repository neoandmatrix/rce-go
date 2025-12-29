package docker

import (
	"fmt"

	"github.com/docker/go-units"
	"github.com/moby/moby/api/types/container"

	"rce/config"
	"rce/types"
)

type ContainerConfigBuilder struct {
	req      types.SubmissionRequest
	hostPath string
}

func NewContainerConfigBuilder(req types.SubmissionRequest, hostPath string) *ContainerConfigBuilder {
	return &ContainerConfigBuilder{
		req:      req,
		hostPath: hostPath,
	}
}

func (b *ContainerConfigBuilder) BuildConfig() *container.Config {
	// Split into two steps: compile first, then execute
	runCmd := []string{"sh", "-c", "go build -o /tmp/solution main.go && { time /tmp/solution | head -n 50; } 2>&1"}

	return &container.Config{
		Image:           config.SandboxImage,
		Cmd:             runCmd,
		WorkingDir:      config.WorkingDir,
		NetworkDisabled: true,
		Tty:             false,
		OpenStdin:       true,
		StdinOnce:       true,
		// User: ,
		// StopTimeout:  	 &timeout,
	}
}

func (b *ContainerConfigBuilder) BuildHostConfig() *container.HostConfig {
	return &container.HostConfig{
		Runtime:        b.getRuntime(),
		Binds:          b.getBinds(),
		Resources:      b.getResourceLimits(),
		CapDrop:        b.getCapabilities(),
		ReadonlyRootfs: true,
		SecurityOpt:    b.getSecurityOptions(),
		Privileged:     false,
		AutoRemove:     true,
		Tmpfs:          b.getTmpfsConfig(),
		MaskedPaths: []string{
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
			"/proc/self/environ", // Mask environment variables
			"/proc/*/environ",    // Mask other process envs
			"/proc/*/cmdline",    // Mask other process command lines
		},
		ReadonlyPaths: []string{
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
		},
	}
}

func (b *ContainerConfigBuilder) getRuntime() string {
	return "runsc"
}

func (b *ContainerConfigBuilder) getBinds() []string {
	return []string{
		fmt.Sprintf("%s:%s:ro", b.hostPath, config.WorkingDir),
	}
}

func (b *ContainerConfigBuilder) getResourceLimits() container.Resources {
	memoryBytes := b.req.MemoryLimit * 1024 * 1024
	var pidLimit int64 = 40

	return container.Resources{
		Memory:     memoryBytes,
		MemorySwap: memoryBytes,
		NanoCPUs:   1e9,
		PidsLimit:  &pidLimit,
		Ulimits: []*units.Ulimit{
			{Name: "stack", Soft: 8388608, Hard: 8388608},
			{Name: "nofile", Soft: 256, Hard: 512},
		},
	}
}

func (b *ContainerConfigBuilder) getCapabilities() []string {
	return []string{"ALL"}
}

func (b *ContainerConfigBuilder) getSecurityOptions() []string {
	return []string{
		"no-new-privileges:true",
	}
}

func (b *ContainerConfigBuilder) getTmpfsConfig() map[string]string {
	return map[string]string{
		"/tmp":         "rw,size=64m,exec,nodev,nosuid",
		"/root/.cache": "rw,size=64m,noexec,nodev,nosuid",
		"/go/pkg":      "rw,size=64m,noexec,nodev,nosuid",
	}
}
