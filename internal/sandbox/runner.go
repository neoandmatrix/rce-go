package sandbox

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

	"rce/internal/judge/languages"
	"rce/internal/models"
)

const (
	compileTimeout  = 30 * time.Second
	defaultOutputKB = 256
	statsDrainWait  = 500 * time.Millisecond
)

// Limits are the per-execution resource limits for a single run step.
type Limits struct {
	TimeLimitSec int
	MemoryMB     int64
	OutputKB     int64
}

// CompileResult is the outcome of a compile step.
type CompileResult struct {
	OK       bool    // compilation succeeded (exit code 0)
	Stderr   string  // compiler diagnostics
	Duration float64 // seconds
	SysErr   error   // judge-side failure (not a user compile error)
}

// RunResult is the outcome of one run step (one test case).
type RunResult struct {
	Stdout         []byte
	Stderr         []byte
	ExitCode       int
	Duration       float64 // seconds
	PeakMemoryKB   int64
	TimedOut       bool
	OOMKilled      bool
	OutputExceeded bool
	SysErr         error
}

// Job is a prepared workspace for one submission: compile once, run many times.
type Job interface {
	Compile(ctx context.Context) CompileResult
	Run(ctx context.Context, input []byte, lim Limits) RunResult
	Close() error
}

// Runner prepares a judging job for a given language + source.
type Runner interface {
	Prepare(ctx context.Context, lang models.Language, source []byte) (Job, error)
}

// Executor is the Docker/gVisor-backed Runner. It also exposes Execute for the
// raw-run (/submit) path, which is a compile + single run with no comparison.
type Executor struct {
	client *client.Client
}

func NewExecutor(cli *client.Client) *Executor {
	return &Executor{client: cli}
}

// Prepare creates a host workspace (src + build dirs), writes the source file,
// and returns a Job bound to that workspace.
func (e *Executor) Prepare(ctx context.Context, lang models.Language, source []byte) (Job, error) {
	id := uuid.New().String()
	root := filepath.Join(os.TempDir(), "rce-jobs", id)
	srcDir := filepath.Join(root, "src")
	buildDir := filepath.Join(root, "build")

	for _, d := range []string{srcDir, buildDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			os.RemoveAll(root)
			return nil, fmt.Errorf("create workspace: %w", err)
		}
	}
	if err := os.WriteFile(filepath.Join(srcDir, lang.SourceFile), source, 0o644); err != nil {
		os.RemoveAll(root)
		return nil, fmt.Errorf("write source: %w", err)
	}

	return &dockerJob{
		client:   e.client,
		lang:     lang,
		root:     root,
		srcDir:   srcDir,
		buildDir: buildDir,
	}, nil
}

// Execute is the raw-run convenience path for /submit: compile, then run once
// against the provided stdin, with no expected-output comparison.
func (e *Executor) Execute(req models.SubmissionRequest) models.SubmissionResponse {
	ctx := context.Background()

	lang, ok := languages.Lookup(req.Language)
	if !ok {
		if req.Language == "" {
			lang = languages.Go // backward-compatible default
		} else {
			return models.SubmissionResponse{Status: models.StatusSystemError, Stderr: "unsupported language: " + req.Language}
		}
	}

	source, err := base64.StdEncoding.DecodeString(req.SourceCode)
	if err != nil {
		return models.SubmissionResponse{Status: models.StatusSystemError, Stderr: "invalid base64 in source_code: " + err.Error()}
	}
	stdin, err := base64.StdEncoding.DecodeString(req.Stdin)
	if err != nil {
		return models.SubmissionResponse{Status: models.StatusSystemError, Stderr: "invalid base64 in stdin: " + err.Error()}
	}

	job, err := e.Prepare(ctx, lang, source)
	if err != nil {
		return models.SubmissionResponse{Status: models.StatusSystemError, Stderr: err.Error()}
	}
	defer job.Close()

	if c := job.Compile(ctx); c.SysErr != nil {
		return models.SubmissionResponse{Status: models.StatusSystemError, Stderr: c.SysErr.Error()}
	} else if !c.OK {
		return models.SubmissionResponse{Status: models.StatusCompileError, Stderr: c.Stderr, ExecutionTime: c.Duration}
	}

	r := job.Run(ctx, stdin, Limits{TimeLimitSec: req.TimeLimit, MemoryMB: req.MemoryLimit})
	if r.SysErr != nil {
		return models.SubmissionResponse{Status: models.StatusSystemError, Stderr: r.SysErr.Error()}
	}

	status := ResourceVerdict(r)
	if status == "" {
		status = models.StatusAccepted // raw run: a clean exit is "accepted"
	}
	return models.SubmissionResponse{
		Status:        status,
		Stdout:        string(r.Stdout),
		Stderr:        string(r.Stderr),
		ExecutionTime: r.Duration,
		MemoryUsed:    r.PeakMemoryKB,
	}
}

// ResourceVerdict returns a terminal verdict (TLE/MLE/OLE/RE) for a run, or ""
// if the program exited cleanly and output comparison is required. Centralising
// the precedence here keeps the raw-run and judge paths consistent.
func ResourceVerdict(r RunResult) string {
	switch {
	case r.TimedOut:
		return models.StatusTimeLimit
	case r.OOMKilled:
		return models.StatusMemoryLimit
	case r.OutputExceeded:
		return models.StatusOutputLimit
	case r.ExitCode != 0:
		return models.StatusRuntimeError
	default:
		return ""
	}
}

// dockerJob is a prepared workspace on the host bound to one submission.
type dockerJob struct {
	client   *client.Client
	lang     models.Language
	root     string
	srcDir   string
	buildDir string
}

func (j *dockerJob) Close() error {
	return os.RemoveAll(j.root)
}

// Compile runs the language's compile command in a container that may write to
// /build. Interpreted languages (no CompileCmd) succeed immediately.
func (j *dockerJob) Compile(ctx context.Context) CompileResult {
	if !j.lang.Compiled() {
		return CompileResult{OK: true}
	}
	start := time.Now()

	cfg := buildContainerConfig(j.lang, j.lang.CompileCmd, false)
	hc := buildHostConfig(j.srcDir, j.buildDir, true, 0)

	id, err := j.create(ctx, cfg, hc)
	if err != nil {
		return CompileResult{SysErr: err}
	}
	defer j.remove(ctx, id)

	if _, err := j.client.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return CompileResult{SysErr: fmt.Errorf("start compile: %w", err)}
	}

	cctx, cancel := context.WithTimeout(ctx, compileTimeout)
	defer cancel()
	waitCh := j.client.ContainerWait(cctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})

	select {
	case err := <-waitCh.Error:
		if cctx.Err() != nil {
			return CompileResult{OK: false, Stderr: "compilation timed out", Duration: time.Since(start).Seconds()}
		}
		return CompileResult{SysErr: fmt.Errorf("wait compile: %w", err)}
	case status := <-waitCh.Result:
		_, stderr, _, lerr := j.readLogs(ctx, id, 0)
		if lerr != nil {
			return CompileResult{SysErr: lerr}
		}
		return CompileResult{
			OK:       status.StatusCode == 0,
			Stderr:   string(stderr),
			Duration: time.Since(start).Seconds(),
		}
	case <-cctx.Done():
		return CompileResult{OK: false, Stderr: "compilation timed out", Duration: time.Since(start).Seconds()}
	}
}

// Run executes the compiled/interpreted solution once, feeding input on stdin
// and enforcing the given limits.
func (j *dockerJob) Run(ctx context.Context, input []byte, lim Limits) RunResult {
	start := time.Now()

	outputCap := int(lim.OutputKB) * 1024
	if outputCap <= 0 {
		outputCap = defaultOutputKB * 1024
	}

	cfg := buildContainerConfig(j.lang, j.lang.RunCmd, true)
	hc := buildHostConfig(j.srcDir, j.buildDir, false, lim.MemoryMB)

	id, err := j.create(ctx, cfg, hc)
	if err != nil {
		return RunResult{SysErr: err}
	}
	defer j.remove(ctx, id)

	if err := j.attachStdin(ctx, id, input); err != nil {
		return RunResult{SysErr: err}
	}

	if _, err := j.client.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return RunResult{SysErr: fmt.Errorf("start run: %w", err)}
	}

	// Sample peak memory for the container's lifetime.
	statsResp, err := j.client.ContainerStats(ctx, id, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		return RunResult{SysErr: fmt.Errorf("stats: %w", err)}
	}
	defer statsResp.Body.Close()
	peakCh := make(chan uint64, 1)
	go func() { peakCh <- peakMemoryFromStats(statsResp.Body) }()

	waitCh := j.client.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})

	var exitCode int
	select {
	case err := <-waitCh.Error:
		return RunResult{SysErr: fmt.Errorf("wait run: %w", err)}
	case status := <-waitCh.Result:
		exitCode = int(status.StatusCode)
	case <-time.After(time.Duration(lim.TimeLimitSec) * time.Second):
		j.remove(ctx, id) // force-kill; also ends the stats stream
		return RunResult{
			TimedOut:     true,
			Duration:     float64(lim.TimeLimitSec),
			PeakMemoryKB: bytesToKB(readPeak(peakCh)),
		}
	}

	duration := time.Since(start).Seconds()
	peak := bytesToKB(readPeak(peakCh))

	stdout, stderr, exceeded, lerr := j.readLogs(ctx, id, outputCap)
	if lerr != nil {
		return RunResult{SysErr: lerr, Duration: duration, PeakMemoryKB: peak}
	}

	oom := false
	if insp, err := j.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{Size: false}); err == nil {
		oom = insp.Container.State.OOMKilled
	}

	return RunResult{
		Stdout:         stdout,
		Stderr:         stderr,
		ExitCode:       exitCode,
		Duration:       duration,
		PeakMemoryKB:   peak,
		OOMKilled:      oom,
		OutputExceeded: exceeded,
	}
}

func (j *dockerJob) create(ctx context.Context, cfg *container.Config, hc *container.HostConfig) (string, error) {
	resp, err := j.client.ContainerCreate(ctx, client.ContainerCreateOptions{Config: cfg, HostConfig: hc})
	if err != nil {
		return "", fmt.Errorf("container create: %w", err)
	}
	return resp.ID, nil
}

func (j *dockerJob) remove(ctx context.Context, id string) {
	// Best-effort; ignore errors (e.g. already removed).
	_, _ = j.client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
}

func (j *dockerJob) attachStdin(ctx context.Context, id string, input []byte) error {
	hijacked, err := j.client.ContainerAttach(ctx, id, client.ContainerAttachOptions{
		Stream: true,
		Stdin:  true,
		Stdout: true,
		Stderr: true,
	})
	if err != nil {
		return fmt.Errorf("attach stdin: %w", err)
	}
	go func() {
		io.Copy(hijacked.Conn, bytes.NewReader(input))
		hijacked.CloseWrite()
	}()
	return nil
}

// readLogs demultiplexes the container's stdout/stderr. If cap > 0, stdout is
// capped at cap bytes and exceeded reports whether the program produced more.
func (j *dockerJob) readLogs(ctx context.Context, id string, cap int) (stdout, stderr []byte, exceeded bool, err error) {
	out, err := j.client.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return nil, nil, false, fmt.Errorf("logs: %w", err)
	}
	defer out.Close()

	outW := &cappedWriter{limit: cap}
	var errBuf bytes.Buffer
	if _, err := stdcopy.StdCopy(outW, &errBuf, out); err != nil {
		return nil, nil, false, fmt.Errorf("stdcopy: %w", err)
	}
	return outW.buf.Bytes(), errBuf.Bytes(), outW.exceeded, nil
}

// cappedWriter buffers up to limit bytes (0 = unlimited) and records whether the
// limit was exceeded. It never returns an error, so the underlying copy keeps
// draining (the excess is discarded rather than stored).
type cappedWriter struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	if w.limit > 0 {
		remaining := w.limit - w.buf.Len()
		if remaining <= 0 {
			w.exceeded = true
			return len(p), nil
		}
		if len(p) > remaining {
			w.exceeded = true
			w.buf.Write(p[:remaining])
			return len(p), nil
		}
	}
	return w.buf.Write(p)
}
