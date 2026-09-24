// Package judge is the judging engine: it turns a code runner into an online
// judge by compiling a submission once and running it against a set of hidden
// test cases, comparing output to decide a verdict.
package judge

import (
	"context"
	"encoding/base64"
	"fmt"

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

// Judge compiles the submission and evaluates it against req.TestCases, returning
// a single aggregated verdict. Evaluation stops at the first non-AC test case
// (ADR-0005). Per-test classification precedence is TLE > MLE > OLE > RE, then
// output comparison (AC/WA).
func (e *Engine) Judge(ctx context.Context, req models.JudgeRequest) (result models.JudgeResult) {
	lang, ok := languages.Lookup(req.Language)
	if !ok {
		return sysErr(fmt.Sprintf("unsupported language %q (supported: %v)", req.Language, languages.Supported()))
	}

	source, err := base64.StdEncoding.DecodeString(req.SourceCode)
	if err != nil {
		return sysErr("invalid base64 in source_code: " + err.Error())
	}

	job, err := e.runner.Prepare(ctx, lang, source)
	if err != nil {
		return sysErr(err.Error())
	}
	defer func() {
		if err := job.Close(); err != nil {
			result = sysErr("cleanup workspace: " + err.Error())
		}
	}()

	// 1. Compile once.
	if c := job.Compile(ctx); c.SysErr != nil {
		return sysErr(c.SysErr.Error())
	} else if !c.OK {
		return models.JudgeResult{
			Status:        models.StatusCompileError,
			Stderr:        c.Stderr,
			ExecutionTime: c.Duration,
		}
	}

	checker := CheckerFor(req.CheckerType)
	lim := sandbox.Limits{
		TimeLimitSec: req.TimeLimit,
		MemoryMB:     req.MemoryLimit,
		OutputKB:     req.OutputLimit,
	}

	var maxTime float64
	var maxMem int64

	// 2. Run each test case; stop at the first failure.
	for i, tc := range req.TestCases {
		input, err := base64.StdEncoding.DecodeString(tc.Input)
		if err != nil {
			return sysErr(fmt.Sprintf("invalid base64 in test %d input: %v", i+1, err))
		}
		expected, err := base64.StdEncoding.DecodeString(tc.ExpectedOutput)
		if err != nil {
			return sysErr(fmt.Sprintf("invalid base64 in test %d expected_output: %v", i+1, err))
		}

		r := job.Run(ctx, input, lim)
		if r.SysErr != nil {
			return sysErr(r.SysErr.Error())
		}
		if r.Duration > maxTime {
			maxTime = r.Duration
		}
		if r.PeakMemoryKB > maxMem {
			maxMem = r.PeakMemoryKB
		}

		// Resource verdict (TLE/MLE/OLE/RE) takes precedence over comparison.
		if v := sandbox.ResourceVerdict(r); v != "" {
			return failure(v, i+1, r, maxTime, maxMem)
		}
		if !checker.Match(expected, r.Stdout) {
			return failure(models.StatusWrongAnswer, i+1, r, maxTime, maxMem)
		}
	}

	// 3. All test cases passed.
	return models.JudgeResult{
		Status:        models.StatusAccepted,
		ExecutionTime: maxTime,
		MemoryUsed:    maxMem,
	}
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
