// Package queue defines the asynq tasks exchanged between the API and judge
// workers (ADR-0001). PostgreSQL stays the source of truth for submission state;
// a task only says "this submission id needs judging", so a lost or duplicated
// task can always be repaired from the database.
package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

const (
	// TypeJudgeSubmission is the task type for judging one stored submission.
	TypeJudgeSubmission = "judge:submission"
	// QueueJudge is the asynq queue judge tasks are placed on.
	QueueJudge = "judge"
)

// JudgePayload is the wire format of a judge task.
type JudgePayload struct {
	SubmissionID uuid.UUID `json:"submission_id"`
}

// TaskOptions are the per-task delivery settings.
type TaskOptions struct {
	Timeout  time.Duration
	MaxRetry int
}

// NewJudgeTask builds a judge task. The submission id doubles as the asynq task
// id, so enqueueing the same submission while a task for it is pending, active
// or retrying is rejected by Redis instead of creating a duplicate. That makes
// re-enqueueing from the sweeper idempotent.
func NewJudgeTask(id uuid.UUID, opts TaskOptions) (*asynq.Task, error) {
	payload, err := json.Marshal(JudgePayload{SubmissionID: id})
	if err != nil {
		return nil, fmt.Errorf("encode judge payload: %w", err)
	}
	return asynq.NewTask(TypeJudgeSubmission, payload,
		asynq.TaskID(id.String()),
		asynq.Queue(QueueJudge),
		asynq.Timeout(opts.Timeout),
		asynq.MaxRetry(opts.MaxRetry),
	), nil
}

// ParseJudgePayload decodes a judge task's payload.
func ParseJudgePayload(t *asynq.Task) (JudgePayload, error) {
	var p JudgePayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return JudgePayload{}, fmt.Errorf("decode judge payload: %w", err)
	}
	if p.SubmissionID == uuid.Nil {
		return JudgePayload{}, errors.New("judge payload has no submission id")
	}
	return p, nil
}

// Enqueuer schedules submissions for judging.
type Enqueuer interface {
	EnqueueJudge(ctx context.Context, id uuid.UUID) error
}

// Client is the asynq-backed Enqueuer.
type Client struct {
	client *asynq.Client
	opts   TaskOptions
}

func NewClient(redis asynq.RedisConnOpt, opts TaskOptions) *Client {
	return &Client{client: asynq.NewClient(redis), opts: opts}
}

// EnqueueJudge enqueues a judge task. A task that already exists for this
// submission counts as success.
func (c *Client) EnqueueJudge(ctx context.Context, id uuid.UUID) error {
	task, err := NewJudgeTask(id, c.opts)
	if err != nil {
		return err
	}
	if _, err := c.client.EnqueueContext(ctx, task); err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
		return fmt.Errorf("enqueue judge task: %w", err)
	}
	return nil
}

func (c *Client) Close() error { return c.client.Close() }
