package judge

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"rce/internal/models"
	"rce/internal/sandbox"
)

// --- fakes -------------------------------------------------------------------

// fakeJob returns scripted compile/run results, letting us drive the engine
// without Docker. It records how many times Run was called so tests can assert
// stop-on-first-failure.
type fakeJob struct {
	compile  sandbox.CompileResult
	runs     []sandbox.RunResult
	runCalls int
	closed   bool
	closeErr error
}

func (j *fakeJob) Compile(ctx context.Context) sandbox.CompileResult { return j.compile }

func (j *fakeJob) Run(ctx context.Context, input []byte, lim sandbox.Limits) sandbox.RunResult {
	r := j.runs[j.runCalls]
	j.runCalls++
	return r
}

func (j *fakeJob) Close() error { j.closed = true; return j.closeErr }

type fakeRunner struct {
	job         *fakeJob
	prepareErr  error
	prepareLang models.Language
}

func (f *fakeRunner) Prepare(ctx context.Context, lang models.Language, source []byte) (sandbox.Job, error) {
	f.prepareLang = lang
	if f.prepareErr != nil {
		return nil, f.prepareErr
	}
	return f.job, nil
}

// helpers
func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func req(runs ...models.TestCase) models.JudgeRequest {
	return models.JudgeRequest{
		Language:    "go",
		SourceCode:  b64("package main"),
		TimeLimit:   2,
		MemoryLimit: 256,
		TestCases:   runs,
	}
}

func tc(input, expected string) models.TestCase {
	return models.TestCase{Input: b64(input), ExpectedOutput: b64(expected)}
}

// --- tests -------------------------------------------------------------------

func TestJudge_AllAccepted(t *testing.T) {
	job := &fakeJob{
		compile: sandbox.CompileResult{OK: true},
		runs: []sandbox.RunResult{
			{Stdout: []byte("3\n"), Duration: 0.10, PeakMemoryKB: 1000},
			{Stdout: []byte("7"), Duration: 0.25, PeakMemoryKB: 2048},
		},
	}
	e := New(&fakeRunner{job: job})

	res := e.Judge(context.Background(), req(tc("1 2", "3"), tc("3 4", "7")))

	if res.Status != models.StatusAccepted {
		t.Fatalf("status = %q, want AC (%+v)", res.Status, res)
	}
	if res.ExecutionTime != 0.25 {
		t.Fatalf("ExecutionTime = %v, want max 0.25", res.ExecutionTime)
	}
	if res.MemoryUsed != 2048 {
		t.Fatalf("MemoryUsed = %d, want max 2048", res.MemoryUsed)
	}
	if job.runCalls != 2 {
		t.Fatalf("runCalls = %d, want 2", job.runCalls)
	}
	if !job.closed {
		t.Fatalf("expected job.Close() to be called")
	}
}

func TestJudge_WrongAnswerStopsAtFirstFailure(t *testing.T) {
	job := &fakeJob{
		compile: sandbox.CompileResult{OK: true},
		runs: []sandbox.RunResult{
			{Stdout: []byte("3")},       // test 1: AC
			{Stdout: []byte("WRONG")},   // test 2: WA -> stop
			{Stdout: []byte("ignored")}, // test 3: must NOT run
		},
	}
	e := New(&fakeRunner{job: job})

	res := e.Judge(context.Background(), req(tc("1 2", "3"), tc("3 4", "7"), tc("5 6", "11")))

	if res.Status != models.StatusWrongAnswer {
		t.Fatalf("status = %q, want WA", res.Status)
	}
	if res.FailedTest != 2 {
		t.Fatalf("FailedTest = %d, want 2", res.FailedTest)
	}
	if job.runCalls != 2 {
		t.Fatalf("runCalls = %d, want 2 (stop on first failure)", job.runCalls)
	}
}

func TestJudge_CompileError(t *testing.T) {
	job := &fakeJob{compile: sandbox.CompileResult{OK: false, Stderr: "syntax error", Duration: 0.4}}
	e := New(&fakeRunner{job: job})

	res := e.Judge(context.Background(), req(tc("x", "y")))

	if res.Status != models.StatusCompileError {
		t.Fatalf("status = %q, want CE", res.Status)
	}
	if res.Stderr != "syntax error" {
		t.Fatalf("Stderr = %q, want compiler diagnostics", res.Stderr)
	}
	if job.runCalls != 0 {
		t.Fatalf("runCalls = %d, want 0 (no runs after CE)", job.runCalls)
	}
}

func TestJudge_WorkspaceCleanupFailureBecomesSystemError(t *testing.T) {
	job := &fakeJob{
		compile:  sandbox.CompileResult{OK: true},
		runs:     []sandbox.RunResult{{Stdout: []byte("ok")}},
		closeErr: errors.New("permission denied"),
	}
	e := New(&fakeRunner{job: job})

	res := e.Judge(context.Background(), req(tc("", "ok")))

	if res.Status != models.StatusSystemError {
		t.Fatalf("status = %q, want SystemError", res.Status)
	}
	if !job.closed {
		t.Fatal("expected cleanup attempt")
	}
}

func TestJudge_ResourceVerdicts(t *testing.T) {
	cases := []struct {
		name string
		run  sandbox.RunResult
		want string
	}{
		{"TLE", sandbox.RunResult{TimedOut: true}, models.StatusTimeLimit},
		{"MLE", sandbox.RunResult{OOMKilled: true}, models.StatusMemoryLimit},
		{"OLE", sandbox.RunResult{OutputExceeded: true}, models.StatusOutputLimit},
		{"RE", sandbox.RunResult{ExitCode: 1}, models.StatusRuntimeError},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			job := &fakeJob{compile: sandbox.CompileResult{OK: true}, runs: []sandbox.RunResult{c.run}}
			e := New(&fakeRunner{job: job})
			res := e.Judge(context.Background(), req(tc("in", "out")))
			if res.Status != c.want {
				t.Fatalf("status = %q, want %q", res.Status, c.want)
			}
			if res.FailedTest != 1 {
				t.Fatalf("FailedTest = %d, want 1", res.FailedTest)
			}
		})
	}
}

func TestJudge_UnsupportedLanguage(t *testing.T) {
	e := New(&fakeRunner{job: &fakeJob{}})
	r := req(tc("a", "b"))
	r.Language = "brainfuck"
	res := e.Judge(context.Background(), r)
	if res.Status != models.StatusSystemError {
		t.Fatalf("status = %q, want SystemError", res.Status)
	}
}

func TestJudge_BadBase64Source(t *testing.T) {
	e := New(&fakeRunner{job: &fakeJob{}})
	r := req(tc("a", "b"))
	r.SourceCode = "!!!not base64!!!"
	res := e.Judge(context.Background(), r)
	if res.Status != models.StatusSystemError {
		t.Fatalf("status = %q, want SystemError", res.Status)
	}
}

func TestJudge_ExactCheckerRejectsWhitespaceDiff(t *testing.T) {
	job := &fakeJob{
		compile: sandbox.CompileResult{OK: true},
		runs:    []sandbox.RunResult{{Stdout: []byte("1  2")}},
	}
	e := New(&fakeRunner{job: job})
	r := req(tc("in", "1 2"))
	r.CheckerType = "exact"
	res := e.Judge(context.Background(), r)
	if res.Status != models.StatusWrongAnswer {
		t.Fatalf("status = %q, want WA under exact checker", res.Status)
	}
}

type failingTests struct{}

func (failingTests) Len() int { return 1 }
func (failingTests) Load(context.Context, int) ([]byte, []byte, error) {
	return nil, nil, errors.New("blob store unavailable")
}

func TestEvaluate_InfrastructureFailuresAreErrors(t *testing.T) {
	spec := Spec{Source: []byte("x"), TimeLimit: time.Second, MemoryMB: 64}

	job := &fakeJob{compile: sandbox.CompileResult{OK: true}}
	if _, err := New(&fakeRunner{job: job}).Evaluate(context.Background(), spec, failingTests{}); !errors.Is(err, ErrInfrastructure) {
		t.Fatalf("test load failure: err = %v, want ErrInfrastructure", err)
	}
	if !job.closed {
		t.Fatal("workspace must be closed on failure")
	}

	job = &fakeJob{compile: sandbox.CompileResult{OK: true}, runs: []sandbox.RunResult{{SysErr: errors.New("docker gone")}}}
	tests := InlineTests{{Input: []byte("1"), Expected: []byte("1")}}
	if _, err := New(&fakeRunner{job: job}).Evaluate(context.Background(), spec, tests); !errors.Is(err, ErrInfrastructure) {
		t.Fatalf("sandbox failure: err = %v, want ErrInfrastructure", err)
	}
}

type limitRecordingJob struct {
	lim sandbox.Limits
}

func (j *limitRecordingJob) Compile(context.Context) sandbox.CompileResult {
	return sandbox.CompileResult{OK: true}
}

func (j *limitRecordingJob) Run(_ context.Context, _ []byte, lim sandbox.Limits) sandbox.RunResult {
	j.lim = lim
	return sandbox.RunResult{Stdout: []byte("ok")}
}

func (j *limitRecordingJob) Close() error { return nil }

type jobRunner struct{ job sandbox.Job }

func (r jobRunner) Prepare(context.Context, models.Language, []byte) (sandbox.Job, error) {
	return r.job, nil
}

func TestEvaluate_PassesSubSecondLimitsToSandbox(t *testing.T) {
	job := &limitRecordingJob{}
	spec := Spec{TimeLimit: 1500 * time.Millisecond, MemoryMB: 128, OutputKB: 32}
	res, err := New(jobRunner{job}).Evaluate(context.Background(), spec, InlineTests{{Input: nil, Expected: []byte("ok")}})
	if err != nil || res.Status != models.StatusAccepted {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
	want := sandbox.Limits{TimeLimit: 1500 * time.Millisecond, MemoryMB: 128, OutputKB: 32}
	if job.lim != want {
		t.Fatalf("limits = %+v, want %+v", job.lim, want)
	}
}
