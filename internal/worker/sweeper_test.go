package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakeStaleLister struct {
	ids                            []uuid.UUID
	queuedBefore, processingBefore time.Time
}

func (f *fakeStaleLister) ListStaleSubmissions(_ context.Context, q, p time.Time, _ int) ([]uuid.UUID, error) {
	f.queuedBefore, f.processingBefore = q, p
	return f.ids, nil
}

type fakeEnqueuer struct {
	got  []uuid.UUID
	fail map[uuid.UUID]bool
}

func (f *fakeEnqueuer) EnqueueJudge(_ context.Context, id uuid.UUID) error {
	if f.fail[id] {
		return errors.New("redis down")
	}
	f.got = append(f.got, id)
	return nil
}

func TestSweepOnce_ReenqueuesStaleSubmissions(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	lister := &fakeStaleLister{ids: []uuid.UUID{a, b, c}}
	enq := &fakeEnqueuer{fail: map[uuid.UUID]bool{b: true}}
	s := NewSweeper(lister, enq, 2*time.Minute, 11*time.Minute, time.Second, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	n, err := s.SweepOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(enq.got) != 2 || enq.got[0] != a || enq.got[1] != c {
		t.Fatalf("enqueued %v (n=%d); one failure must not stop the batch", enq.got, n)
	}
	if !lister.queuedBefore.Equal(now.Add(-2*time.Minute)) || !lister.processingBefore.Equal(now.Add(-11*time.Minute)) {
		t.Fatalf("cutoffs = %v / %v", lister.queuedBefore, lister.processingBefore)
	}
}
