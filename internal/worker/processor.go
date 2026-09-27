// Package worker turns queued submissions into verdicts. A Processor handles one
// asynq judge task; a Sweeper repairs submissions whose task was lost.
//
// Correctness rests on PostgreSQL, not the queue: a submission is judged only by
// the worker that wins ClaimSubmission, and only that claim can complete it. The
// queue may deliver a task twice, late, or never; duplicates lose the claim and
// missing tasks are re-enqueued by the Sweeper.
package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"rce/internal/db"
	"rce/internal/judge"
	"rce/internal/judge/languages"
	"rce/internal/models"
	"rce/internal/queue"
	"rce/internal/testcases"
)

const releaseTimeout = 10 * time.Second

// Store is the subset of db.Repository the processor uses.
type Store interface {
	GetSubmission(ctx context.Context, id uuid.UUID) (models.SubmissionRecord, error)
	ClaimSubmission(ctx context.Context, id uuid.UUID, startedAt, staleBefore time.Time) error
	ReleaseSubmission(ctx context.Context, id uuid.UUID) error
	CompleteSubmission(ctx context.Context, id uuid.UUID, result db.SubmissionCompletion) error
	GetProblemJudgeConfig(ctx context.Context, id uuid.UUID) (models.ProblemJudgeConfig, error)
	ListTestCases(ctx context.Context, problemID uuid.UUID) ([]models.StoredTestCase, error)
}

// TestOpener opens a test case's input and expected output (testcases.Service).
type TestOpener interface {
	Open(ctx context.Context, metadata models.StoredTestCase) (testcases.OpenedTestCase, error)
}

// Evaluator judges a decoded submission (judge.Engine).
type Evaluator interface {
	Evaluate(ctx context.Context, spec judge.Spec, tests judge.TestSource) (models.JudgeResult, error)
}

type Processor struct {
	store      Store
	tests      TestOpener
	judge      Evaluator
	staleAfter time.Duration
	log        *slog.Logger

	now           func() time.Time
	isLastAttempt func(context.Context) bool
}

func NewProcessor(store Store, tests TestOpener, judge Evaluator, staleAfter time.Duration, log *slog.Logger) *Processor {
	return &Processor{
		store:         store,
		tests:         tests,
		judge:         judge,
		staleAfter:    staleAfter,
		log:           log,
		now:           time.Now,
		isLastAttempt: lastAsynqAttempt,
	}
}

func lastAsynqAttempt(ctx context.Context) bool {
	n, ok1 := asynq.GetRetryCount(ctx)
	max, ok2 := asynq.GetMaxRetry(ctx)
	return ok1 && ok2 && n >= max
}

// ProcessTask implements asynq.Handler.
func (p *Processor) ProcessTask(ctx context.Context, t *asynq.Task) error {
	payload, err := queue.ParseJudgePayload(t)
	if err != nil {
		return fmt.Errorf("%w: %w", err, asynq.SkipRetry)
	}
	err = p.Process(ctx, payload.SubmissionID)
	if err != nil && p.isLastAttempt(ctx) {
		// An exhausted task is archived under its id (the submission id), which
		// would make every later re-enqueue a no-op conflict and strand the
		// submission. Drop the task instead: PostgreSQL still shows it
		// unfinished, so the Sweeper enqueues a fresh task once it goes stale.
		p.log.Error("giving up on task; sweeper will re-enqueue",
			"submission_id", payload.SubmissionID, "error", err)
		return nil
	}
	return err
}

// Process judges one submission. A nil return means the task is done: either a
// verdict was stored or another worker owns the submission. A non-nil return
// asks the queue to retry; the submission has been released back to queued.
func (p *Processor) Process(ctx context.Context, id uuid.UUID) error {
	log := p.log.With("submission_id", id)
	now := p.now()
	if err := p.store.ClaimSubmission(ctx, id, now, now.Add(-p.staleAfter)); err != nil {
		if errors.Is(err, db.ErrStateConflict) {
			// Finished, missing, or being judged by a live worker: a duplicate
			// delivery. Nothing to do.
			log.Info("submission not claimable; skipping duplicate task")
			return nil
		}
		return fmt.Errorf("claim: %w", err)
	}

	result, err := p.judgeClaimed(ctx, id)
	if err != nil {
		var perm permanentError
		switch {
		case errors.As(err, &perm):
			log.Error("submission cannot be judged", "error", err)
			result = models.JudgeResult{Status: models.StatusSystemError}
		case p.isLastAttempt(ctx):
			log.Error("judging failed on final attempt", "error", err)
			result = models.JudgeResult{Status: models.StatusSystemError}
		default:
			log.Warn("judging failed; will retry", "error", err)
			p.release(id, log)
			return err
		}
	}

	if err := p.store.CompleteSubmission(ctx, id, completion(result, p.now())); err != nil {
		if errors.Is(err, db.ErrStateConflict) {
			// A stale-claim takeover finished it first; both verdicts judged the
			// same immutable source, so keeping the first one is correct.
			log.Warn("submission completed by another worker")
			return nil
		}
		p.release(id, log)
		return fmt.Errorf("complete: %w", err)
	}
	log.Info("submission judged", "verdict", result.Status,
		"time_s", result.ExecutionTime, "memory_kb", result.MemoryUsed)
	return nil
}

// permanentError marks failures retrying cannot fix (bad stored data).
type permanentError struct{ error }

func (p *Processor) judgeClaimed(ctx context.Context, id uuid.UUID) (models.JudgeResult, error) {
	sub, err := p.store.GetSubmission(ctx, id)
	if err != nil {
		return models.JudgeResult{}, fmt.Errorf("load submission: %w", err)
	}
	lang, ok := languages.Lookup(sub.Language)
	if !ok {
		return models.JudgeResult{}, permanentError{fmt.Errorf("unsupported language %q", sub.Language)}
	}
	problem, err := p.store.GetProblemJudgeConfig(ctx, sub.ProblemID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return models.JudgeResult{}, permanentError{err}
		}
		return models.JudgeResult{}, fmt.Errorf("load problem: %w", err)
	}
	cases, err := p.store.ListTestCases(ctx, sub.ProblemID)
	if err != nil {
		return models.JudgeResult{}, fmt.Errorf("list test cases: %w", err)
	}
	if len(cases) == 0 {
		return models.JudgeResult{}, permanentError{fmt.Errorf("problem %s has no test cases", sub.ProblemID)}
	}

	return p.judge.Evaluate(ctx, judge.Spec{
		Language:    lang,
		Source:      sub.SourceCode,
		TimeLimit:   time.Duration(problem.TimeLimitMS) * time.Millisecond,
		MemoryMB:    problem.MemoryLimitMB,
		OutputKB:    problem.OutputLimitKB,
		CheckerType: problem.CheckerType,
	}, storedTests{opener: p.tests, cases: cases})
}

// release hands a claimed submission back to the queue. It runs on its own
// context because the task context may already be cancelled. If it fails, the
// claim simply goes stale and is reclaimable after staleAfter.
func (p *Processor) release(id uuid.UUID, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), releaseTimeout)
	defer cancel()
	if err := p.store.ReleaseSubmission(ctx, id); err != nil {
		log.Error("release submission", "error", err)
	}
}

func completion(r models.JudgeResult, finishedAt time.Time) db.SubmissionCompletion {
	c := db.SubmissionCompletion{
		State:           models.SubmissionFinished,
		Verdict:         r.Status,
		ExecutionTimeMS: int64(math.Round(r.ExecutionTime * 1000)),
		MemoryUsedKB:    r.MemoryUsed,
		FinishedAt:      finishedAt,
	}
	if r.Status == models.StatusSystemError {
		c.State = models.SubmissionFailed
	}
	if r.Status == models.StatusCompileError {
		c.CompilerOutput = r.Stderr
	}
	if r.FailedTest > 0 {
		n := r.FailedTest
		c.FailedTest = &n
	}
	return c
}

// storedTests adapts cached R2 test cases to judge.TestSource. Each case is read
// only when its turn comes, so memory holds one test case at a time.
type storedTests struct {
	opener TestOpener
	cases  []models.StoredTestCase
}

func (s storedTests) Len() int { return len(s.cases) }

func (s storedTests) Load(ctx context.Context, i int) ([]byte, []byte, error) {
	opened, err := s.opener.Open(ctx, s.cases[i])
	if err != nil {
		return nil, nil, err
	}
	defer opened.Close()
	input, err := io.ReadAll(opened.Input)
	if err != nil {
		return nil, nil, fmt.Errorf("read input: %w", err)
	}
	expected, err := io.ReadAll(opened.ExpectedOutput)
	if err != nil {
		return nil, nil, fmt.Errorf("read expected output: %w", err)
	}
	return input, expected, nil
}
