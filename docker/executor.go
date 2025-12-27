package docker

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"rce/config"
	"rce/types"
)

type Executor struct {
	client *client.Client
}

func NewExecutor(cli *client.Client) *Executor {
	return &Executor{client: cli}
}

func (e *Executor) Execute(req types.SubmissionRequest) types.SubmissionResponse {
	ctx := context.Background()
	submissionID := uuid.New().String()

	// Decode inputs
	source, _ := base64.StdEncoding.DecodeString(req.SourceCode)
	stdin, _ := base64.StdEncoding.DecodeString(req.Stdin)

	// Setup workspace
	hostPath, cleanup, err := e.setupWorkspace(submissionID, source)
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	}
	defer cleanup()

	// Create container
	containerID, err := e.createContainer(ctx, req, hostPath)
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	}
	defer e.client.ContainerRemove(ctx, containerID, client.ContainerRemoveOptions{RemoveLinks: true})

	// Attach stdin
	if err := e.attachStdin(ctx, containerID, stdin); err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	}

	// Execute with timeout
	return e.executeWithTimeout(ctx, containerID, req.TimeLimit)
}

func (e *Executor) setupWorkspace(submissionID string, source []byte) (string, func(), error) {
	hostPath := filepath.Join(os.TempDir(), "rce-jobs", submissionID)
	if err := os.MkdirAll(hostPath, 0755); err != nil {
		return "", nil, fmt.Errorf("failed to create workspace: %w", err)
	}

	err := os.WriteFile(filepath.Join(hostPath, "main.go"), source, 0644)
	if err != nil {
		os.RemoveAll(hostPath)
		return "", nil, fmt.Errorf("failed to write source code: %w", err)
	}

	cleanup := func() { os.RemoveAll(hostPath) }
	return hostPath, cleanup, nil
}

func (e *Executor) createContainer(ctx context.Context, req types.SubmissionRequest, hostPath string) (string, error) {
	runCmd := []string{"sh", "-c", "go build -o /tmp/solution main.go && /tmp/solution"}

	containerConfig := &container.Config{
		Image:           config.SandboxImage,
		Cmd:             runCmd,
		WorkingDir:      config.WorkingDir,
		NetworkDisabled: true,
		Tty:             false,
		OpenStdin:       true,
		StdinOnce:       true,
	}

	hostConfig := &container.HostConfig{
		Runtime: "runsc",
		Binds:   []string{fmt.Sprintf("%s:%s:rw", hostPath, config.WorkingDir)},
		Resources: container.Resources{
			Memory:     req.MemoryLimit * 1024 * 1024,
			MemorySwap: req.MemoryLimit * 1024 * 1024,
			NanoCPUs:   1e9,
		},
		CapDrop:        []string{"ALL"},
		ReadonlyRootfs: true,
		SecurityOpt:    []string{"no-new-privileges:true"},
		Privileged:     false,
		AutoRemove:     true,
		Tmpfs: map[string]string{
			"/tmp":         "rw,size=128m,exec,nodev,nosuid",
			"/root/.cache": "rw,size=128m,noexec,nodev,nosuid",
			"/go/pkg":      "rw,size=128m,noexec,nodev,nosuid",
		},
	}

	resp, err := e.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:     containerConfig,
		HostConfig: hostConfig,
	})
	if err != nil {
		return "", fmt.Errorf("container creation failed: %w", err)
	}

	return resp.ID, nil
}

func (e *Executor) attachStdin(ctx context.Context, containerID string, stdin []byte) error {
	hijacked, err := e.client.ContainerAttach(ctx, containerID, client.ContainerAttachOptions{
		Stream: true,
		Stdin:  true,
		Stdout: true,
		Stderr: true,
	})
	if err != nil {
		return err
	}

	go func() {
		io.Copy(hijacked.Conn, bytes.NewReader(stdin))
		hijacked.CloseWrite()
	}()

	return nil
}

func (e *Executor) executeWithTimeout(ctx context.Context, containerID string, timeLimit int) types.SubmissionResponse {
	startTime := time.Now()

	if _, err := e.client.ContainerStart(ctx, containerID, client.ContainerStartOptions{}); err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: "Failed to start container"}
	}

	statusCh := e.client.ContainerWait(ctx, containerID, client.ContainerWaitOptions{
		Condition: container.WaitConditionNotRunning,
	})

	var status container.WaitResponse
	select {
	case err := <-statusCh.Error:
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	case status = <-statusCh.Result:
		// Container exited normally
	case <-time.After(time.Duration(timeLimit) * time.Second):
		e.client.ContainerKill(ctx, containerID, client.ContainerKillOptions{})
		return types.SubmissionResponse{Status: "TLE", ExecutionTime: float64(timeLimit)}
	}

	duration := time.Since(startTime).Seconds()
	return e.processResults(ctx, containerID, status, duration)
}

func (e *Executor) processResults(ctx context.Context, containerID string, status container.WaitResponse, duration float64) types.SubmissionResponse {
	out, _ := e.client.ContainerLogs(ctx, containerID, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
	})
	defer out.Close()

	var stdoutBuf bytes.Buffer
	io.Copy(&stdoutBuf, out)

	verdict := "Accepted"
	if status.StatusCode != 0 {
		verdict = "RE"
	}

	return types.SubmissionResponse{
		Status:        verdict,
		Stdout:        stdoutBuf.String(),
		Stderr:        "",
		ExecutionTime: duration,
	}
}