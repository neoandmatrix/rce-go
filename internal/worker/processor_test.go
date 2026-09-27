package worker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"rce/internal/db"
	"rce/internal/judge"
	"rce/internal/models"
	"rce/internal/queue"
	"rce/internal/testcases"
)

// --- fakes -------------------------------------------------------------------

type fakeStore struct {
	sub       models.SubmissionRecord
	problem   models.ProblemJudgeConfig
	cases     []models.StoredTestCase
	claimErr  error
	listErr   error
	doneErr   error
	claims    int
	staleSeen time.Time
	released  int
	completed *db.SubmissionCompletion
}

func (s *fakeStore) GetSubmission(context.Context, uuid.UUID) (models.SubmissionRecord, error) {
	return s.sub, nil
}

func (s *fakeStore) ClaimSubmission(_ context.Context, _ uuid.UUID, _, staleBefore time.Time) error {
	s.claims++
	s.staleSeen = staleBefore
	return s.claimErr
}

func (s *fakeStore) ReleaseSubmission(context.Context, uuid.UUID) error {
	s.released++
	return nil
}

func (s *fakeStore) CompleteSubmission(_ context.Context, _ uuid.UUID, c db.SubmissionCompletion) error {
	if s.doneErr != nil {
		return s.doneErr
	}
	s.completed = &c
	return nil
}

func (s *fakeStore) GetProblemJudgeConfig(context.Context, uuid.UUID) (models.ProblemJudgeConfig, error) {
	return s.problem, nil
}

func (s *fakeStore) ListTestCases(context.Context, uuid.UUID) ([]models.StoredTestCase, error) {
	return s.cases, s.listErr
}

type fakeOpener map[uuid.UUID][2]string

func (f fakeOpener) Open(_ context.Context, m models.StoredTestCase) (testcases.OpenedTestCase, error) {
	data, ok := f[m.ID]
	if !ok {
		return testcases.OpenedTestCase{}, errors.New("blob unavailable")
	}
	return testcases.OpenedTestCase{
		Metadata:       m,
		Input:          io.NopCloser(bytes.NewBufferString(data[0])),
		ExpectedOutput: io.NopCloser(bytes.NewBufferString(data[1])),
	}, nil
}

type fakeEvaluator struct {
	result models.JudgeResult
	err    error
	spec   judge.Spec
	loaded [][2]string
}

func (f *fakeEvaluator) Evaluate(ctx context.Context, spec judge.Spec, tests judge.TestSource) (models.JudgeResult, error) {
	f.spec = spec
	for i := 0; i < tests.Len(); i++ {
		in, out, err := tests.Load(ctx, i)
		if err != nil {
			return models.JudgeResult{}, err
		}
		f.loaded = append(f.loaded, [2]string{string(in), string(out)})
	}
	return f.result, f.err
}

func fixture() (*fakeStore, fakeOpener) {
	problemID := uuid.New()
	tc := models.StoredTestCase{ID: uuid.New(), ProblemID: problemID, Position: 1}
	store := &fakeStore{
		sub: models.SubmissionRecord{ID: uuid.New(), ProblemID: problemID, Language: "cpp", SourceCode: []byte("int main(){}")},
		problem: models.ProblemJudgeConfig{
			ID: problemID, TimeLimitMS: 1500, MemoryLimitMB: 256, OutputLimitKB: 64, CheckerType: "exact",
		},
		cases: []models.StoredTestCase{tc},
	}
	return store, fakeOpener{tc.ID: {"1 2\n", "3\n"}}
}

func newProcessor(store *fakeStore, opener fakeOpener, eval *fakeEvaluator, last bool) *Processor {
	p := NewProcessor(store, opener, eval, 11*time.Minute, slog.New(slog.NewTextHandler(io.Discard, nil)))
	fixed := time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return fixed }
	p.isLastAttempt = func(context.Context) bool { return last }
	return p
}

// --- tests -------------------------------------------------------------------

func TestProcess_StoresVerdictWithProblemLimits(t *testing.T) {
	store, opener := fixture()
	eval := &fakeEvaluator{result: models.JudgeResult{Status: models.StatusWrongAnswer, FailedTest: 1, ExecutionTime: 0.2345, MemoryUsed: 900}}
	p := newProcessor(store, opener, eval, false)

	if err := p.Process(context.Background(), store.sub.ID); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if eval.spec.TimeLimit != 1500*time.Millisecond || eval.spec.MemoryMB != 256 || eval.spec.OutputKB != 64 || eval.spec.CheckerType != "exact" {
		t.Fatalf("spec did not carry problem limits: %+v", eval.spec)
	}
	if eval.spec.Language.Name != "cpp" || string(eval.spec.Source) != "int main(){}" {
		t.Fatalf("spec did not carry submission: %+v", eval.spec)
	}
	if len(eval.loaded) != 1 || eval.loaded[0] != [2]string{"1 2\n", "3\n"} {
		t.Fatalf("test data not loaded from opener: %v", eval.loaded)
	}
	if want := p.now().Add(-11 * time.Minute); !store.staleSeen.Equal(want) {
		t.Fatalf("stale cutoff = %v, want %v", store.staleSeen, want)
	}
	c := store.completed
	if c == nil || c.State != models.SubmissionFinished || c.Verdict != models.StatusWrongAnswer ||
		c.ExecutionTimeMS != 235 || c.MemoryUsedKB != 900 || c.FailedTest == nil || *c.FailedTest != 1 {
		t.Fatalf("completion = %+v", c)
	}
}

func TestProcess_CompileErrorKeepsCompilerOutput(t *testing.T) {
	store, opener := fixture()
	eval := &fakeEvaluator{result: models.JudgeResult{Status: models.StatusCompileError, Stderr: "main.cpp:1: error"}}
	if err := newProcessor(store, opener, eval, false).Process(context.Background(), store.sub.ID); err != nil {
		t.Fatal(err)
	}
	if store.completed.CompilerOutput != "main.cpp:1: error" || store.completed.FailedTest != nil {
		t.Fatalf("completion = %+v", store.completed)
	}
}

func TestProcess_DuplicateDeliveryIsANoop(t *testing.T) {
	store, opener := fixture()
	store.claimErr = db.ErrStateConflict
	eval := &fakeEvaluator{}
	if err := newProcessor(store, opener, eval, false).Process(context.Background(), store.sub.ID); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if eval.spec.Source != nil || store.completed != nil || store.released != 0 {
		t.Fatal("unclaimed submission must not be judged, completed, or released")
	}
}

func TestProcess_TransientFailureReleasesAndRetries(t *testing.T) {
	store, opener := fixture()
	eval := &fakeEvaluator{err: judge.ErrInfrastructure}
	err := newProcessor(store, opener, eval, false).Process(context.Background(), store.sub.ID)
	if !errors.Is(err, judge.ErrInfrastructure) {
		t.Fatalf("Process error = %v, want infrastructure error for retry", err)
	}
	if store.released != 1 || store.completed != nil {
		t.Fatalf("released=%d completed=%+v; want release and no verdict", store.released, store.completed)
	}
}

func TestProcess_FinalAttemptRecordsSystemError(t *testing.T) {
	store, opener := fixture()
	eval := &fakeEvaluator{err: judge.ErrInfrastructure}
	if err := newProcessor(store, opener, eval, true).Process(context.Background(), store.sub.ID); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if c := store.completed; c == nil || c.State != models.SubmissionFailed || c.Verdict != models.StatusSystemError {
		t.Fatalf("completion = %+v, want failed/SystemError", c)
	}
}

func TestProcess_PermanentProblemsFailWithoutRetry(t *testing.T) {
	cases := map[string]func(*fakeStore){
		"no test cases":        func(s *fakeStore) { s.cases = nil },
		"unsupported language": func(s *fakeStore) { s.sub.Language = "cobol" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			store, opener := fixture()
			mutate(store)
			if err := newProcessor(store, opener, &fakeEvaluator{}, false).Process(context.Background(), store.sub.ID); err != nil {
				t.Fatalf("Process: %v", err)
			}
			if c := store.completed; c == nil || c.State != models.SubmissionFailed {
				t.Fatalf("completion = %+v, want failed", c)
			}
		})
	}
}

func TestProcess_TestLoadFailureIsTransient(t *testing.T) {
	store, _ := fixture()
	eval := &fakeEvaluator{}
	err := newProcessor(store, fakeOpener{}, eval, false).Process(context.Background(), store.sub.ID)
	if err == nil || store.released != 1 {
		t.Fatalf("err=%v released=%d; want retry after blob failure", err, store.released)
	}
}

func TestProcess_CompletionLostToAnotherWorkerIsANoop(t *testing.T) {
	store, opener := fixture()
	store.doneErr = db.ErrStateConflict
	eval := &fakeEvaluator{result: models.JudgeResult{Status: models.StatusAccepted}}
	if err := newProcessor(store, opener, eval, false).Process(context.Background(), store.sub.ID); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if store.released != 0 {
		t.Fatal("must not release a submission another worker completed")
	}
}

func TestProcessTask_FinalAttemptDropsTaskForSweeper(t *testing.T) {
	store, opener := fixture()
	store.claimErr = errors.New("database unavailable")
	task, err := queue.NewJudgeTask(store.sub.ID, queue.TaskOptions{Timeout: time.Minute, MaxRetry: 3})
	if err != nil {
		t.Fatal(err)
	}

	if err := newProcessor(store, opener, &fakeEvaluator{}, false).ProcessTask(context.Background(), task); err == nil {
		t.Fatal("non-final attempt must return the error so asynq retries")
	}
	if err := newProcessor(store, opener, &fakeEvaluator{}, true).ProcessTask(context.Background(), task); err != nil {
		t.Fatalf("final attempt returned %v; an archived task would block sweeper re-enqueue", err)
	}
}
