package queue

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func TestJudgeTaskRoundTrip(t *testing.T) {
	id := uuid.New()
	task, err := NewJudgeTask(id, TaskOptions{Timeout: time.Minute, MaxRetry: 3})
	if err != nil {
		t.Fatal(err)
	}
	if task.Type() != TypeJudgeSubmission {
		t.Fatalf("type = %q", task.Type())
	}
	got, err := ParseJudgePayload(task)
	if err != nil || got.SubmissionID != id {
		t.Fatalf("payload = %+v, %v", got, err)
	}
}

func TestParseJudgePayloadRejectsBadPayloads(t *testing.T) {
	for _, payload := range []string{"not json", `{}`, `{"submission_id":"00000000-0000-0000-0000-000000000000"}`} {
		if _, err := ParseJudgePayload(asynq.NewTask(TypeJudgeSubmission, []byte(payload))); err == nil {
			t.Fatalf("payload %q accepted", payload)
		}
	}
}
