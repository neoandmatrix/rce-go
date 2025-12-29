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
	runCmd := []string{"sh", "-c", "go build -o /tmp/solution main.go && /tmp/solution | head -n 50"}

	return &container.Config{
		Image:           config.SandboxImage,
		Cmd:             runCmd,
		WorkingDir:      config.WorkingDir,
		NetworkDisabled: true,
		Tty:             false,
		OpenStdin:       true,
		StdinOnce:       true,
		Env: []string{
			"GOCACHE=/tmp/go-cache", // Use tmpfs for build cache
			"GOTMPDIR=/tmp",         // Use tmpfs for Go temporary files
			"HOME=/tmp",             // Prevent access to /root
		},
		// User:            "nobody:nogroup", // Run as unprivileged user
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
		// Remove MaskedPaths and ReadonlyPaths - they don't work reliably with gVisor
		// Instead rely on custom stripped-down image + gVisor's own isolation
	}
}

func (b *ContainerConfigBuilder) getRuntime() string {
	return "runsc"
}

func (b *ContainerConfigBuilder) getBinds() []string {
	return []string{
		fmt.Sprintf("%s:%s:rw", b.hostPath, config.WorkingDir),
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
		"seccomp=unconfined", // gVisor handles syscall filtering internally
	}
}

func (b *ContainerConfigBuilder) getTmpfsConfig() map[string]string {
	return map[string]string{
		"/tmp":         "rw,size=128m,exec,nodev,nosuid",
		"/root/.cache": "rw,size=64m,noexec,nodev,nosuid",
		"/go/pkg":      "rw,size=64m,noexec,nodev,nosuid",
	}
}
