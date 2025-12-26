package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"

	// "github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
)

// --- Types ---

type SubmissionRequest struct {
	Language    string `json:"language"`     // "go" supported in this iteration
	SourceCode  string `json:"source_code"`  // Base64 encoded
	Stdin       string `json:"stdin"`        // Base64 encoded
	MemoryLimit int64  `json:"memory_limit"` // In Megabytes (e.g., 512)
	TimeLimit   int    `json:"time_limit"`   // In Seconds (e.g., 2)
}

type SubmissionResponse struct {
	Status        string  `json:"status"` // Accepted, TLE, MLE, RE, CE, SystemError
	Stdout        string  `json:"stdout"`
	Stderr        string  `json:"stderr"`
	ExecutionTime float64 `json:"execution_time"`
}

// --- Constants ---

const (
	SandboxImage = "golang:1.24-alpine" // Minimal image for Go execution
	WorkingDir   = "/app"
)

func main() {
	// Initialize Docker Client
	cli, err := client.New(client.FromEnv)
	if err != nil {
		log.Fatalf("Failed to initialize Docker client: %v", err)
	}

	mux := http.NewServeMux()

	mux.HandleFunc("/submit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			json.NewEncoder(w).Encode(map[string]string{"error": "Method not allowed"})
			return
		}

		var req SubmissionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "Invalid request format"})
			return
		}

		result := executeSubmission(cli, req)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(result)
	})

	log.Println("RCE Engine running on :8080")
	if err := http.ListenAndServe(":8080", mux); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}

func executeSubmission(cli *client.Client, req SubmissionRequest) SubmissionResponse {
	ctx := context.Background()
	submissionID := uuid.New().String()

	// 1. Decode Inputs
	source, _ := base64.StdEncoding.DecodeString(req.SourceCode)
	stdin, _ := base64.StdEncoding.DecodeString(req.Stdin)

	// 2. Setup Local Workspace (Temporary directory on host)
	hostPath := filepath.Join(os.TempDir(), "rce-jobs", submissionID)
	os.MkdirAll(hostPath, 0755)
	defer os.RemoveAll(hostPath) // Clean up after execution

	// Write source code to file
	err := os.WriteFile(filepath.Join(hostPath, "main.go"), source, 0644)
	if err != nil {
		return SubmissionResponse{Status: "SystemError", Stderr: "Failed to write source code"}
	}

	// 3. Define Container Configuration
	// Compile to /tmp (writable tmpfs) and execute from there
	runCmd := []string{"sh", "-c", "go build -o /tmp/solution main.go && /tmp/solution"}

	containerConfig := &container.Config{
		Image:           SandboxImage,
		Cmd:             runCmd,
		WorkingDir:      WorkingDir,
		NetworkDisabled: true, // SECURITY: Kill network access
		Tty:             false,
		OpenStdin:       true,
		StdinOnce:       true,
	}

	// 4. HostConfig: The SECURITY Boundary
	hostConfig := &container.HostConfig{
		// CRITICAL: Tells Docker to use gVisor runtime
		Runtime: "runsc",

		// Mount the temporary host path into the container
		Binds: []string{fmt.Sprintf("%s:%s:rw", hostPath, WorkingDir)},

		// Resource Limits
		Resources: container.Resources{
			Memory:       req.MemoryLimit * 1024 * 1024, // MLE Protection
			MemorySwap:   req.MemoryLimit * 1024 * 1024, // Disable Swap
			NanoCPUs:     1e9,                           // 1.0 CPU Core
			// PidsLimit:    ,                    // Limit fork bombs
		},

		// Enhanced security
		CapDrop:        []string{"ALL"}, // Drop all Linux capabilities
		ReadonlyRootfs: true,            // Sandbox cannot write to its own system files
		SecurityOpt:    []string{"no-new-privileges:true"}, // Prevent privilege escalation
		Privileged:     false,
		AutoRemove:     true,                    // Auto cleanup

		Tmpfs: map[string]string{
			"/tmp":         "rw,size=128m,exec,nodev,nosuid",
			"/root/.cache": "rw,size=128m,noexec,nodev,nosuid",
			"/go/pkg":      "rw,size=128m,noexec,nodev,nosuid",
		},
	}

	// 5. Create and Start Container
	resp, err := cli.ContainerCreate(ctx, client.ContainerCreateOptions{Config: containerConfig, HostConfig: hostConfig})
	if err != nil {
		return SubmissionResponse{Status: "SystemError", Stderr: fmt.Sprintf("Container creation failed: %v", err)}
	}
	defer cli.ContainerRemove(ctx, resp.ID, client.ContainerRemoveOptions{RemoveLinks: true})

	// 6. Attach and pipe Stdin
	hijacked, err := cli.ContainerAttach(ctx, resp.ID, client.ContainerAttachOptions{
		Stream: true, Stdin: true, Stdout: true, Stderr: true,
	})
	if err == nil {
		go func() {
			io.Copy(hijacked.Conn, bytes.NewReader(stdin))
			hijacked.CloseWrite()
		}()
	}

	// 7. Execution with TLE Safety Net
	startTime := time.Now()
	if _, err := cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		return SubmissionResponse{Status: "SystemError", Stderr: "Failed to start container"}
	}

	// Wait for container to exit or timeout
	statusCh := cli.ContainerWait(ctx, resp.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})

	var status container.WaitResponse
	select {
	case err := <-statusCh.Error:
		return SubmissionResponse{Status: "SystemError", Stderr: err.Error()}
	case status = <-statusCh.Result:
		// Container exited
	case <-time.After(time.Duration(req.TimeLimit) * time.Second):
		cli.ContainerKill(ctx, resp.ID, client.ContainerKillOptions{})
		return SubmissionResponse{Status: "TLE", ExecutionTime: float64(req.TimeLimit)}
	}

	duration := time.Since(startTime).Seconds()

	// 8. Capture Results
	out, _ := cli.ContainerLogs(ctx, resp.ID, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	defer out.Close()

	var stdoutBuf, stderrBuf bytes.Buffer
	// Docker logs contain headers (8 bytes) specifying the stream. stdcopy.StdCopy is preferred,
	// but for simplicity in this iteration:
	io.Copy(&stdoutBuf, out)

	verdict := "Accepted"
	if status.StatusCode != 0 {
		if status.Error != nil && status.Error.Message != "" {
			verdict = "RE" // Runtime Error
		} else {
			verdict = "RE"
		}
	}

	return SubmissionResponse{
		Status:        verdict,
		Stdout:        stdoutBuf.String(),
		Stderr:        stderrBuf.String(),
		ExecutionTime: duration,
	}
}
