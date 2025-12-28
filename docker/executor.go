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
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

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

	source, _ := base64.StdEncoding.DecodeString(req.SourceCode)
	stdin, _ := base64.StdEncoding.DecodeString(req.Stdin)

	hostPath, cleanup, err := e.setupWorkspace(submissionID, source)
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	}
	defer cleanup()

	containerID, err := e.createContainer(ctx, req, hostPath)
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	}
	defer e.client.ContainerRemove(ctx, containerID, client.ContainerRemoveOptions{RemoveLinks: true})

	if err := e.attachStdin(ctx, containerID, stdin); err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	}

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
	configBuilder := NewContainerConfigBuilder(req, hostPath)

	resp, err := e.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:     configBuilder.BuildConfig(),
		HostConfig: configBuilder.BuildHostConfig(),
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

	// Start collecting stats while container is running
	statsJSON, err := e.client.ContainerStats(ctx, containerID, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	}
	defer statsJSON.Body.Close()

	// Channel to collect stats
	statsCh := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 8192)
		if n, err := statsJSON.Body.Read(buf); err == nil {
			statsCh <- buf[:n]
		}
	}()

	statusCh := e.client.ContainerWait(ctx, containerID, client.ContainerWaitOptions{
		Condition: container.WaitConditionNotRunning,
	})

	var status container.WaitResponse
	var stats []byte

	select {
	case err := <-statusCh.Error:
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	case status = <-statusCh.Result:
		stats = <-statsCh // Get the stats we collected
	case <-time.After(time.Duration(timeLimit) * time.Second):
		fmt.Println("attempting to remove")
		killResult, err := e.client.ContainerRemove(ctx, containerID, client.ContainerRemoveOptions{Force: true})
		fmt.Println(killResult, " error ", err)
		return types.SubmissionResponse{Status: "TLE", ExecutionTime: float64(timeLimit)}
	}

	// NOW check the state after container stopped
	

	duration := time.Since(startTime).Seconds()
	fmt.Println("Stats:", string(stats))
	return e.processResults(ctx, containerID, status, duration)
}

func (e *Executor) processResults(ctx context.Context, containerID string, status container.WaitResponse, duration float64) types.SubmissionResponse {

	out, err := e.client.ContainerLogs(ctx, containerID, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
	})
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error(), ExecutionTime: duration}
	}
	defer out.Close()

	var stdoutBuf, stderrBuf bytes.Buffer
	if _, err := stdcopy.StdCopy(&stdoutBuf, &stderrBuf, out); err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error(), ExecutionTime: duration}
	}

	stateJson, err := e.client.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{Size: false})
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	}
	isOOMKilled := stateJson.Container.State.OOMKilled

	if isOOMKilled {
		return types.SubmissionResponse{Status: "MLE", Stderr: "", ExecutionTime: duration}
	}

	verdict := "Accepted"
	if status.StatusCode != 0 {
		verdict = "RE"
		// fmt.Println(state)
	}

	return types.SubmissionResponse{
		Status:        verdict,
		Stdout:        stdoutBuf.String(),
		Stderr:        stderrBuf.String(),
		ExecutionTime: duration,
	}
}
