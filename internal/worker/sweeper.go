package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"rce/internal/queue"
)

const sweepBatch = 100

// StaleLister finds submissions that may have lost their queue task.
type StaleLister interface {
	ListStaleSubmissions(ctx context.Context, queuedBefore, processingBefore time.Time, limit int) ([]uuid.UUID, error)
}

// Sweeper closes the gap between the PostgreSQL insert and the Redis enqueue
// (two separate writes) and recovers submissions whose worker died. It simply
// re-enqueues every stale submission: the task id is the submission id, so
// tasks that still exist are not duplicated, and ClaimSubmission decides who
// actually judges. Every worker may run one; no coordination is needed.
type Sweeper struct {
	store            StaleLister
	enqueuer         queue.Enqueuer
	queuedStaleAfter time.Duration
	staleAfter       time.Duration
	interval         time.Duration
	log              *slog.Logger
	now              func() time.Time
}

func NewSweeper(store StaleLister, enqueuer queue.Enqueuer, queuedStaleAfter, staleAfter, interval time.Duration, log *slog.Logger) *Sweeper {
	return &Sweeper{
		store:            store,
		enqueuer:         enqueuer,
		queuedStaleAfter: queuedStaleAfter,
		staleAfter:       staleAfter,
		interval:         interval,
		log:              log,
		now:              time.Now,
	}
}

// Run sweeps every interval until ctx is cancelled.
func (s *Sweeper) Run(ctx context.Context) {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		if n, err := s.SweepOnce(ctx); err != nil {
			s.log.Error("sweep stale submissions", "error", err)
		} else if n > 0 {
			s.log.Info("ensured stale submissions are enqueued", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// SweepOnce re-enqueues one batch of stale submissions and returns how many
// enqueue calls succeeded, including no-op calls for tasks that still exist.
func (s *Sweeper) SweepOnce(ctx context.Context) (int, error) {
	now := s.now()
	ids, err := s.store.ListStaleSubmissions(ctx, now.Add(-s.queuedStaleAfter), now.Add(-s.staleAfter), sweepBatch)
	if err != nil {
		return 0, err
	}
	enqueued := 0
	for _, id := range ids {
		if err := s.enqueuer.EnqueueJudge(ctx, id); err != nil {
			s.log.Error("re-enqueue submission", "submission_id", id, "error", err)
			continue
		}
		enqueued++
	}
	return enqueued, nil
}
