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
	dockerGraceTime = 15 * time.Second
	cleanupTimeout  = 10 * time.Second
	compileOutputKB = 64
	defaultOutputKB = 256
	statsDrainWait  = 500 * time.Millisecond
	logDrainWait    = 5 * time.Second
)

// Limits are the per-execution resource limits for a single run step.
type Limits struct {
	TimeLimit time.Duration
	MemoryMB  int64
	OutputKB  int64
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
	// supervisor is the host path of the rce-init binary (InstallSupervisor).
	// Empty means runs are unsupervised and memory comes from Docker stats.
	supervisor string
	// buildCaches maps a language name to its warm build cache directory.
	buildCaches map[string]string
}

func NewExecutor(cli *client.Client) *Executor {
	return &Executor{client: cli}
}

// Prepare creates a host workspace (src + build dirs), writes the source file,
// and returns a Job bound to that workspace.
func (e *Executor) Prepare(ctx context.Context, lang models.Language, source []byte) (Job, error) {
	id := uuid.New().String()
	root := filepath.Join(jobsRoot(), id)
	srcDir := filepath.Join(root, "src")
	buildDir := filepath.Join(root, "build")

	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create workspace root: %w", err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		os.RemoveAll(root)
		return nil, fmt.Errorf("secure workspace root: %w", err)
	}
	for _, d := range []string{srcDir, buildDir} {
		if err := os.Mkdir(d, 0o750); err != nil {
			os.RemoveAll(root)
			return nil, fmt.Errorf("create workspace: %w", err)
		}
		if err := os.Chmod(d, 0o750); err != nil {
			os.RemoveAll(root)
			return nil, fmt.Errorf("secure workspace directory: %w", err)
		}
	}

	uid, gid := sandboxIdentity()
	if os.Geteuid() == 0 {
		for _, d := range []string{srcDir, buildDir} {
			if err := os.Chown(d, uid, gid); err != nil {
				os.RemoveAll(root)
				return nil, fmt.Errorf("set workspace ownership: %w", err)
			}
		}
	}
	sourcePath := filepath.Join(srcDir, lang.SourceFile)
	if err := os.WriteFile(sourcePath, source, 0o640); err != nil {
		os.RemoveAll(root)
		return nil, fmt.Errorf("write source: %w", err)
	}
	if err := os.Chmod(sourcePath, 0o640); err != nil {
		os.RemoveAll(root)
		return nil, fmt.Errorf("secure source permissions: %w", err)
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(sourcePath, uid, gid); err != nil {
			os.RemoveAll(root)
			return nil, fmt.Errorf("set source ownership: %w", err)
		}
	}

	return &dockerJob{
		client:     e.client,
		lang:       lang,
		root:       root,
		srcDir:     srcDir,
		buildDir:   buildDir,
		user:       fmt.Sprintf("%d:%d", uid, gid),
		supervisor: e.supervisor,
		buildCache: e.buildCaches[lang.Name],
	}, nil
}

// sandboxIdentity uses the worker's numeric identity when it is already
// unprivileged. If the worker runs as root (common when it owns a Docker socket),
// user code runs as nobody instead. This assumes a rootful local Docker daemon
// without user-namespace remapping; deployment startup validation must reject or
// translate IDs for rootless/userns-remapped daemons before production use.
func sandboxIdentity() (uid, gid int) {
	uid, gid = os.Geteuid(), os.Getegid()
	if uid == 0 {
		return 65534, 65534
	}
	return uid, gid
}

// Execute is the raw-run convenience path for /submit: compile, then run once
// against the provided stdin, with no expected-output comparison.
func (e *Executor) Execute(ctx context.Context, req models.SubmissionRequest) (response models.SubmissionResponse) {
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
	defer func() {
		if err := job.Close(); err != nil {
			response = models.SubmissionResponse{Status: models.StatusSystemError, Stderr: "cleanup workspace: " + err.Error()}
		}
	}()

	if c := job.Compile(ctx); c.SysErr != nil {
		return models.SubmissionResponse{Status: models.StatusSystemError, Stderr: c.SysErr.Error()}
	} else if !c.OK {
		return models.SubmissionResponse{Status: models.StatusCompileError, Stderr: c.Stderr, ExecutionTime: c.Duration}
	}

	r := job.Run(ctx, stdin, Limits{TimeLimit: time.Duration(req.TimeLimit) * time.Second, MemoryMB: req.MemoryLimit})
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
	client     *client.Client
	lang       models.Language
	root       string
	srcDir     string
	buildDir   string
	user       string
	supervisor string
	// buildCache is the host path of this language's warm, read-only build
	// cache (InstallBuildCache), or "" to compile cold.
	buildCache string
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
	var cache *cacheMount
	if j.buildCache != "" {
		cache = &cacheMount{env: j.lang.BuildCacheEnv, host: j.buildCache, guest: buildCacheGuest}
	}
	return j.compile(ctx, j.lang.CompileCmd, compileTimeout, cache)
}

// cacheMount exposes a build cache to a compile container through env. With a
// host directory it is bind-mounted read-only (shared, trusted cache); without
// one, guest is a path inside the writable /build (when building the cache).
type cacheMount struct {
	env   string
	host  string
	guest string
}

func (j *dockerJob) compile(ctx context.Context, cmd []string, timeout time.Duration, cache *cacheMount) (result CompileResult) {
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cfg := buildContainerConfig(j.lang, cmd, false, j.user)
	hc := buildHostConfig(j.srcDir, j.buildDir, true, j.lang.CompileMemoryMB)
	if cache != nil && cache.env != "" {
		setEnv(cfg, cache.env, cache.guest)
		if cache.host != "" {
			hc.Binds = append(hc.Binds, cache.host+":"+cache.guest+":ro")
		}
	}

	id, err := j.create(cctx, cfg, hc)
	if err != nil {
		return CompileResult{SysErr: err}
	}
	removed := false
	defer func() {
		if removed {
			return
		}
		if err := j.remove(id); err != nil {
			result.OK = false
			result.SysErr = mergeErrors(result.SysErr, fmt.Errorf("cleanup compile container: %w", err))
		}
	}()

	if _, err := j.client.ContainerStart(cctx, id, client.ContainerStartOptions{}); err != nil {
		return CompileResult{SysErr: fmt.Errorf("start compile: %w", err)}
	}
	output, err := j.followOutput(cctx, id, compileOutputKB*1024)
	if err != nil {
		return CompileResult{SysErr: err}
	}

	waitCh := j.client.ContainerWait(cctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})

	select {
	case err := <-waitCh.Error:
		if cctx.Err() != nil {
			return CompileResult{OK: false, Stderr: "compilation timed out", Duration: time.Since(start).Seconds()}
		}
		return CompileResult{SysErr: fmt.Errorf("wait compile: %w", err)}
	case <-output.limitExceeded:
		if err := j.remove(id); err != nil {
			return CompileResult{SysErr: fmt.Errorf("terminate compile after output limit: %w", err)}
		}
		removed = true
		_, stderr, _, _ := output.wait()
		stderr = append(stderr, []byte("\n...[compiler output limit exceeded]")...)
		return CompileResult{
			OK:       false,
			Stderr:   string(stderr),
			Duration: time.Since(start).Seconds(),
		}
	case status := <-waitCh.Result:
		_, stderr, exceeded, lerr := output.wait()
		if lerr != nil {
			return CompileResult{SysErr: lerr}
		}
		if exceeded {
			stderr = append(stderr, []byte("\n...[compiler diagnostics truncated]")...)
		}
		if status.StatusCode != 0 {
			insp, err := j.client.ContainerInspect(cctx, id, client.ContainerInspectOptions{})
			if err != nil {
				return CompileResult{SysErr: fmt.Errorf("inspect compile: %w", err)}
			}
			stderr = append(stderr, compileFailureNote(status.StatusCode, insp.Container.State.OOMKilled, j.lang.CompileMemoryMB)...)
		}
		return CompileResult{
			OK:       status.StatusCode == 0 && !exceeded,
			Stderr:   string(stderr),
			Duration: time.Since(start).Seconds(),
		}
	case <-cctx.Done():
		return CompileResult{OK: false, Stderr: "compilation timed out", Duration: time.Since(start).Seconds()}
	}
}

// Run executes the compiled/interpreted solution once, feeding input on stdin
// and enforcing the given limits.
func (j *dockerJob) Run(ctx context.Context, input []byte, lim Limits) (result RunResult) {
	start := time.Now()
	opctx, cancel := context.WithTimeout(ctx, lim.TimeLimit+dockerGraceTime)
	defer cancel()

	outputCap := int(lim.OutputKB) * 1024
	if outputCap <= 0 {
		outputCap = defaultOutputKB * 1024
	}

	cmd, nonce := j.lang.RunCmd, ""
	stdin := input
	budget := outputCap
	if j.supervisor != "" {
		n, err := newNonce()
		if err != nil {
			return RunResult{SysErr: err}
		}
		nonce = n
		cmd = append([]string{supervisorGuest}, j.lang.RunCmd...)
		stdin = append([]byte(nonce+"\n"), input...)
		budget += reportAllowance
	}

	cfg := buildContainerConfig(j.lang, cmd, true, j.user)
	hc := buildHostConfig(j.srcDir, j.buildDir, false, lim.MemoryMB)
	if j.supervisor != "" {
		hc.Binds = append(hc.Binds, j.supervisor+":"+supervisorGuest+":ro")
	}

	id, err := j.create(opctx, cfg, hc)
	if err != nil {
		return RunResult{SysErr: err}
	}
	removed := false
	defer func() {
		if removed {
			return
		}
		if err := j.remove(id); err != nil {
			result.SysErr = mergeErrors(result.SysErr, fmt.Errorf("cleanup run container: %w", err))
		}
	}()

	if err := j.attachStdin(opctx, id, stdin); err != nil {
		return RunResult{SysErr: err}
	}

	if _, err := j.client.ContainerStart(opctx, id, client.ContainerStartOptions{}); err != nil {
		return RunResult{SysErr: fmt.Errorf("start run: %w", err)}
	}
	execCtx, stopExecution := context.WithTimeout(opctx, lim.TimeLimit)
	defer stopExecution()

	output, err := j.followOutput(execCtx, id, budget)
	if err != nil {
		if execCtx.Err() != nil {
			if removeErr := j.remove(id); removeErr != nil {
				return RunResult{SysErr: fmt.Errorf("execution deadline and cleanup failed: %v: %w", execCtx.Err(), removeErr)}
			}
			removed = true
			return RunResult{TimedOut: true, Duration: lim.TimeLimit.Seconds()}
		}
		return RunResult{SysErr: err}
	}

	// Sample peak memory for the container's lifetime.
	statsResp, err := j.client.ContainerStats(execCtx, id, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		if execCtx.Err() != nil {
			if removeErr := j.remove(id); removeErr != nil {
				return RunResult{SysErr: fmt.Errorf("execution deadline and cleanup failed: %v: %w", execCtx.Err(), removeErr)}
			}
			removed = true
			return RunResult{TimedOut: true, Duration: lim.TimeLimit.Seconds()}
		}
		return RunResult{SysErr: fmt.Errorf("stats: %w", err)}
	}
	defer statsResp.Body.Close()
	peakCh := make(chan uint64, 1)
	go func() { peakCh <- peakMemoryFromStats(statsResp.Body) }()

	waitCh := j.client.ContainerWait(execCtx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})

	var exitCode int
	select {
	case err := <-waitCh.Error:
		if execCtx.Err() != nil {
			if removeErr := j.remove(id); removeErr != nil {
				return RunResult{SysErr: fmt.Errorf("execution deadline and cleanup failed: %v: %w", execCtx.Err(), removeErr)}
			}
			removed = true
			return RunResult{TimedOut: true, Duration: lim.TimeLimit.Seconds(), PeakMemoryKB: bytesToKB(readPeak(peakCh))}
		}
		return RunResult{SysErr: fmt.Errorf("wait run: %w", err)}
	case status := <-waitCh.Result:
		exitCode = int(status.StatusCode)
	case <-output.limitExceeded:
		// Stop output floods immediately instead of allowing Docker's log store to
		// grow until the time limit expires.
		if err := j.remove(id); err != nil {
			return RunResult{SysErr: fmt.Errorf("terminate run after output limit: %w", err)}
		}
		removed = true
		stdout, stderr, _, _ := output.wait()
		stderr, _, _ = extractReport(stderr, nonce)
		return RunResult{
			Stdout:         stdout,
			Stderr:         stderr,
			Duration:       time.Since(start).Seconds(),
			PeakMemoryKB:   bytesToKB(readPeak(peakCh)),
			OutputExceeded: true,
		}
	case <-execCtx.Done():
		if err := j.remove(id); err != nil {
			return RunResult{SysErr: fmt.Errorf("terminate timed-out run: %w", err)}
		}
		removed = true
		return RunResult{
			TimedOut:     true,
			Duration:     lim.TimeLimit.Seconds(),
			PeakMemoryKB: bytesToKB(readPeak(peakCh)),
		}
	}

	duration := time.Since(start).Seconds()
	peak := bytesToKB(readPeak(peakCh))

	stdout, stderr, exceeded, lerr := output.wait()
	if lerr != nil {
		return RunResult{SysErr: lerr, Duration: duration, PeakMemoryKB: peak}
	}
	if nonce != "" {
		// The supervisor's exact figures beat the fallbacks: sampled stats
		// miss programs that exit before Docker's first (~1s) sample, and
		// host wall time includes container startup.
		if clean, r, ok := extractReport(stderr, nonce); ok {
			stderr, peak = clean, r.MaxRSSKB
			duration = float64(r.CPUMicros) / 1e6
		}
	}

	insp, err := j.client.ContainerInspect(opctx, id, client.ContainerInspectOptions{Size: false})
	if err != nil {
		return RunResult{SysErr: fmt.Errorf("inspect run: %w", err), Duration: duration, PeakMemoryKB: peak}
	}

	oom := insp.Container.State.OOMKilled
	if oom && peak == 0 && lim.MemoryMB > 0 {
		// Killed before any measurement: it used at least the whole limit.
		peak = lim.MemoryMB * 1024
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

// compileFailureNote explains a failed compile that the compiler itself may not
// have described: an OOM kill or a signal leaves no diagnostics at all.
func compileFailureNote(exitCode int64, oomKilled bool, memoryMB int64) string {
	switch {
	case oomKilled:
		return fmt.Sprintf("\n[compiler exceeded its %d MB memory limit]", memoryMB)
	case exitCode > 128:
		return fmt.Sprintf("\n[compiler killed by signal %d]", exitCode-128)
	default:
		return fmt.Sprintf("\n[compiler exited with status %d]", exitCode)
	}
}

func mergeErrors(existing, cleanup error) error {
	if existing == nil {
		return cleanup
	}
	return fmt.Errorf("%v; %w", existing, cleanup)
}

func (j *dockerJob) create(ctx context.Context, cfg *container.Config, hc *container.HostConfig) (string, error) {
	resp, err := j.client.ContainerCreate(ctx, client.ContainerCreateOptions{Config: cfg, HostConfig: hc})
	if err != nil {
		return "", fmt.Errorf("container create: %w", err)
	}
	return resp.ID, nil
}

func (j *dockerJob) remove(id string) error {
	// Cleanup must outlive a canceled HTTP/task context. Bound it independently
	// so Docker failures cannot block the worker forever.
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	_, err := j.client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
	return err
}

func (j *dockerJob) attachStdin(ctx context.Context, id string, input []byte) error {
	hijacked, err := j.client.ContainerAttach(ctx, id, client.ContainerAttachOptions{
		Stream: true,
		Stdin:  true,
	})
	if err != nil {
		return fmt.Errorf("attach stdin: %w", err)
	}
	go func() {
		defer hijacked.Close()
		io.Copy(hijacked.Conn, bytes.NewReader(input))
		hijacked.CloseWrite()
	}()
	return nil
}

// outputCapture follows stdout/stderr while a container is running. The first
// stream to cross its byte cap notifies Run, which then force-removes the
// container. Keeping capture live is what makes OLE an enforcement mechanism,
// not merely a post-run classification.
type outputCapture struct {
	stdout        *cappedWriter
	stderr        *cappedWriter
	budget        *outputBudget
	limitExceeded <-chan struct{}
	done          <-chan error
}

func (j *dockerJob) followOutput(ctx context.Context, id string, cap int) (*outputCapture, error) {
	out, err := j.client.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     true,
		Tail:       "all",
	})
	if err != nil {
		return nil, fmt.Errorf("follow logs: %w", err)
	}

	exceeded := make(chan struct{}, 1)
	done := make(chan error, 1)
	budget := &outputBudget{remaining: cap, notify: exceeded}
	stdout := &cappedWriter{budget: budget}
	stderr := &cappedWriter{budget: budget}
	go func() {
		defer out.Close()
		_, err := stdcopy.StdCopy(stdout, stderr, out)
		done <- err
	}()

	return &outputCapture{
		stdout:        stdout,
		stderr:        stderr,
		budget:        budget,
		limitExceeded: exceeded,
		done:          done,
	}, nil
}

func (c *outputCapture) wait() (stdout, stderr []byte, exceeded bool, err error) {
	select {
	case err := <-c.done:
		if err != nil {
			return nil, nil, false, fmt.Errorf("stream logs: %w", err)
		}
		return c.stdout.buf.Bytes(), c.stderr.buf.Bytes(), c.budget.exceeded, nil
	case <-time.After(logDrainWait):
		return nil, nil, false, fmt.Errorf("log stream did not close after container stopped")
	}
}

// outputBudget is shared by stdout and stderr so OutputKB is a true combined
// limit rather than allowing each stream to consume the full allowance.
type outputBudget struct {
	remaining int
	exceeded  bool
	notify    chan<- struct{}
}

func (b *outputBudget) reserve(n int) int {
	if b.remaining >= n {
		b.remaining -= n
		return n
	}
	allowed := b.remaining
	b.remaining = 0
	if !b.exceeded {
		b.exceeded = true
		if b.notify != nil {
			select {
			case b.notify <- struct{}{}:
			default:
			}
		}
	}
	return allowed
}

// cappedWriter buffers up to limit bytes (0 = unlimited) and records whether the
// limit was exceeded. It never returns an error, so the underlying copy keeps
// draining (the excess is discarded rather than stored).
type cappedWriter struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
	notify   chan<- struct{}
	budget   *outputBudget
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	if w.budget != nil {
		allowed := w.budget.reserve(len(p))
		if allowed < len(p) {
			w.exceeded = true
		}
		if allowed > 0 {
			w.buf.Write(p[:allowed])
		}
		return len(p), nil
	}
	if w.limit > 0 {
		remaining := w.limit - w.buf.Len()
		if remaining <= 0 {
			w.markExceeded()
			return len(p), nil
		}
		if len(p) > remaining {
			w.markExceeded()
			w.buf.Write(p[:remaining])
			return len(p), nil
		}
	}
	return w.buf.Write(p)
}

func (w *cappedWriter) markExceeded() {
	if w.exceeded {
		return
	}
	w.exceeded = true
	if w.notify != nil {
		select {
		case w.notify <- struct{}{}:
		default:
		}
	}
}
