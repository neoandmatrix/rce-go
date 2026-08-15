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

	source, err := base64.StdEncoding.DecodeString(req.SourceCode)
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: "invalid base64 in source_code: " + err.Error()}
	}
	stdin, err := base64.StdEncoding.DecodeString(req.Stdin)
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: "invalid base64 in stdin: " + err.Error()}
	}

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

	// Stream stats for the container's lifetime and track peak memory usage in
	// a background goroutine. The stats stream ends when the container stops.
	statsResp, err := e.client.ContainerStats(ctx, containerID, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	}
	defer statsResp.Body.Close()

	peakCh := make(chan uint64, 1)
	go func() { peakCh <- peakMemoryFromStats(statsResp.Body) }()

	statusCh := e.client.ContainerWait(ctx, containerID, client.ContainerWaitOptions{
		Condition: container.WaitConditionNotRunning,
	})

	var status container.WaitResponse

	select {
	case err := <-statusCh.Error:
		return types.SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	case status = <-statusCh.Result:
		// Container finished on its own; fall through to result processing.
	case <-time.After(time.Duration(timeLimit) * time.Second):
		// Time limit exceeded: force-remove the container (this also ends the
		// stats stream), then report TLE with whatever peak memory we observed.
		e.client.ContainerRemove(ctx, containerID, client.ContainerRemoveOptions{Force: true})
		return types.SubmissionResponse{
			Status:        "TLE",
			ExecutionTime: float64(timeLimit),
			MemoryUsed:    bytesToKB(readPeak(peakCh)),
		}
	}

	duration := time.Since(startTime).Seconds()
	peak := readPeak(peakCh)
	return e.processResults(ctx, containerID, status, duration, peak)
}

// readPeak returns the peak memory (bytes) reported by the sampler goroutine,
// waiting briefly for the stats stream to drain. It never blocks indefinitely.
func readPeak(ch <-chan uint64) uint64 {
	select {
	case v := <-ch:
		return v
	case <-time.After(500 * time.Millisecond):
		return 0
	}
}

func (e *Executor) processResults(ctx context.Context, containerID string, status container.WaitResponse, duration float64, peakMem uint64) types.SubmissionResponse {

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
		return types.SubmissionResponse{Status: "MLE", ExecutionTime: duration, MemoryUsed: bytesToKB(peakMem)}
	}

	verdict := "Accepted"
	if status.StatusCode != 0 {
		verdict = "RE"
	}

	return types.SubmissionResponse{
		Status:        verdict,
		Stdout:        stdoutBuf.String(),
		Stderr:        stderrBuf.String(),
		ExecutionTime: duration,
		MemoryUsed:    bytesToKB(peakMem),
	}
}
