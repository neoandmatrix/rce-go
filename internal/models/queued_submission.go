package models

import (
	"time"

	"github.com/google/uuid"
)

// CreateSubmissionRequest is the payload for POST /submissions: judge source
// code against a stored problem asynchronously.
//
// UserID is accepted from the body only until authentication lands (Phase 05),
// which will take it from the caller's token instead.
type CreateSubmissionRequest struct {
	UserID     uuid.UUID `json:"user_id"`
	ProblemID  uuid.UUID `json:"problem_id"`
	Language   string    `json:"language"`    // "go", "cpp", "python"
	SourceCode string    `json:"source_code"` // Base64 encoded
}

// SubmissionView is the public representation of a stored submission. Source
// code is intentionally omitted.
type SubmissionView struct {
	ID              uuid.UUID       `json:"id"`
	UserID          uuid.UUID       `json:"user_id"`
	ProblemID       uuid.UUID       `json:"problem_id"`
	Language        string          `json:"language"`
	State           SubmissionState `json:"state"`
	Verdict         *string         `json:"verdict"`
	ExecutionTimeMS *int64          `json:"execution_time_ms"`
	MemoryUsedKB    *int64          `json:"memory_used_kb"`
	FailedTest      *int            `json:"failed_test"`
	CompilerOutput  string          `json:"compiler_output,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	StartedAt       *time.Time      `json:"started_at"`
	FinishedAt      *time.Time      `json:"finished_at"`
}

func NewSubmissionView(s SubmissionRecord) SubmissionView {
	return SubmissionView{
		ID:              s.ID,
		UserID:          s.UserID,
		ProblemID:       s.ProblemID,
		Language:        s.Language,
		State:           s.State,
		Verdict:         s.Verdict,
		ExecutionTimeMS: s.ExecutionTimeMS,
		MemoryUsedKB:    s.MemoryUsedKB,
		FailedTest:      s.FailedTest,
		CompilerOutput:  s.CompilerOutput,
		CreatedAt:       s.CreatedAt,
		StartedAt:       s.StartedAt,
		FinishedAt:      s.FinishedAt,
	}
}
