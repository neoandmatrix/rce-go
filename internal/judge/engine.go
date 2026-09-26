// Package judge is the judging engine: it turns a code runner into an online
// judge by compiling a submission once and running it against a set of hidden
// test cases, comparing output to decide a verdict.
package judge

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"rce/internal/judge/languages"
	"rce/internal/models"
	"rce/internal/sandbox"
)

// Engine evaluates submissions using a sandbox.Runner. Depending on an interface
// (not the concrete Docker executor) keeps the engine unit-testable with a fake
// runner and no Docker daemon.
type Engine struct {
	runner sandbox.Runner
}

// New returns an Engine backed by the given runner.
func New(runner sandbox.Runner) *Engine {
	return &Engine{runner: runner}
}

// Spec is a decoded submission plus the limits it is judged under.
type Spec struct {
	Language    models.Language
	Source      []byte
	TimeLimit   time.Duration // per test case
	MemoryMB    int64         // per test case
	OutputKB    int64         // per test case; 0 => sandbox default
	CheckerType string        // "token" (default) or "exact"
}

// TestSource yields decoded test cases one at a time, so a worker only holds a
// single test's input and expected output in memory while it is being run.
type TestSource interface {
	Len() int
	// Load returns the i-th (0-based) test case's stdin and expected output.
	Load(ctx context.Context, i int) (input, expected []byte, err error)
}

// ErrInfrastructure marks judge-side failures (Docker, storage, cleanup). They
// say nothing about the submission, so callers may retry instead of recording
// a verdict.
var ErrInfrastructure = errors.New("judge infrastructure failure")

func infraErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInfrastructure, fmt.Sprintf(format, args...))
}

// Evaluate compiles spec.Source and runs it against every test case in order,
// returning a single aggregated verdict. Evaluation stops at the first non-AC
// test case (ADR-0005). Per-test classification precedence is TLE > MLE > OLE >
// RE, then output comparison (AC/WA).
//
// A non-nil error wraps ErrInfrastructure and means no verdict was reached; the
// returned result must be ignored in that case.
func (e *Engine) Evaluate(ctx context.Context, spec Spec, tests TestSource) (result models.JudgeResult, err error) {
	job, err := e.runner.Prepare(ctx, spec.Language, spec.Source)
	if err != nil {
		return models.JudgeResult{}, infraErr("prepare workspace: %v", err)
	}
	defer func() {
		if cerr := job.Close(); cerr != nil && err == nil {
			result, err = models.JudgeResult{}, infraErr("cleanup workspace: %v", cerr)
		}
	}()

	// 1. Compile once.
	if c := job.Compile(ctx); c.SysErr != nil {
		return models.JudgeResult{}, infraErr("compile: %v", c.SysErr)
	} else if !c.OK {
		return models.JudgeResult{
			Status:        models.StatusCompileError,
			Stderr:        c.Stderr,
			ExecutionTime: c.Duration,
		}, nil
	}

	checker := CheckerFor(spec.CheckerType)
	lim := sandbox.Limits{
		TimeLimit: spec.TimeLimit,
		MemoryMB:  spec.MemoryMB,
		OutputKB:  spec.OutputKB,
	}

	var maxTime float64
	var maxMem int64

	// 2. Run each test case; stop at the first failure.
	for i := 0; i < tests.Len(); i++ {
		input, expected, err := tests.Load(ctx, i)
		if err != nil {
			return models.JudgeResult{}, infraErr("load test %d: %v", i+1, err)
		}

		r := job.Run(ctx, input, lim)
		if r.SysErr != nil {
			return models.JudgeResult{}, infraErr("run test %d: %v", i+1, r.SysErr)
		}
		if r.Duration > maxTime {
			maxTime = r.Duration
		}
		if r.PeakMemoryKB > maxMem {
			maxMem = r.PeakMemoryKB
		}

		// Resource verdict (TLE/MLE/OLE/RE) takes precedence over comparison.
		if v := sandbox.ResourceVerdict(r); v != "" {
			return failure(v, i+1, r, maxTime, maxMem), nil
		}
		if !checker.Match(expected, r.Stdout) {
			return failure(models.StatusWrongAnswer, i+1, r, maxTime, maxMem), nil
		}
	}

	// 3. All test cases passed.
	return models.JudgeResult{
		Status:        models.StatusAccepted,
		ExecutionTime: maxTime,
		MemoryUsed:    maxMem,
	}, nil
}

// Judge is the synchronous /judge path: it decodes an inline, base64 request and
// evaluates it. Infrastructure failures are reported as a SystemError verdict.
func (e *Engine) Judge(ctx context.Context, req models.JudgeRequest) models.JudgeResult {
	lang, ok := languages.Lookup(req.Language)
	if !ok {
		return sysErr(fmt.Sprintf("unsupported language %q (supported: %v)", req.Language, languages.Supported()))
	}

	source, err := base64.StdEncoding.DecodeString(req.SourceCode)
	if err != nil {
		return sysErr("invalid base64 in source_code: " + err.Error())
	}
	tests, err := decodeInline(req.TestCases)
	if err != nil {
		return sysErr(err.Error())
	}

	result, err := e.Evaluate(ctx, Spec{
		Language:    lang,
		Source:      source,
		TimeLimit:   time.Duration(req.TimeLimit) * time.Second,
		MemoryMB:    req.MemoryLimit,
		OutputKB:    req.OutputLimit,
		CheckerType: req.CheckerType,
	}, tests)
	if err != nil {
		return sysErr(err.Error())
	}
	return result
}

// InlineTests is an in-memory TestSource.
type InlineTests []InlineTest

type InlineTest struct {
	Input, Expected []byte
}

func (t InlineTests) Len() int { return len(t) }

func (t InlineTests) Load(_ context.Context, i int) ([]byte, []byte, error) {
	return t[i].Input, t[i].Expected, nil
}

func decodeInline(cases []models.TestCase) (InlineTests, error) {
	out := make(InlineTests, len(cases))
	for i, tc := range cases {
		input, err := base64.StdEncoding.DecodeString(tc.Input)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 in test %d input: %v", i+1, err)
		}
		expected, err := base64.StdEncoding.DecodeString(tc.ExpectedOutput)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 in test %d expected_output: %v", i+1, err)
		}
		out[i] = InlineTest{Input: input, Expected: expected}
	}
	return out, nil
}

// failure builds a JudgeResult for a failing test case.
func failure(status string, testIndex int, r sandbox.RunResult, maxTime float64, maxMem int64) models.JudgeResult {
	return models.JudgeResult{
		Status:        status,
		FailedTest:    testIndex,
		Stdout:        truncateForResponse(string(r.Stdout)),
		Stderr:        truncateForResponse(string(r.Stderr)),
		ExecutionTime: maxTime,
		MemoryUsed:    maxMem,
	}
}

func sysErr(msg string) models.JudgeResult {
	return models.JudgeResult{Status: models.StatusSystemError, Message: msg}
}

// truncateForResponse caps echoed output so a large stdout/stderr doesn't bloat
// the JSON response. The full output is never required by the client.
const responsePreviewBytes = 4096

func truncateForResponse(s string) string {
	if len(s) <= responsePreviewBytes {
		return s
	}
	return s[:responsePreviewBytes] + "\n...[truncated]"
}
