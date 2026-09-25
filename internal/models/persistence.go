package models

import (
	"time"

	"github.com/google/uuid"
)

type UserRole string

const (
	RoleParticipant UserRole = "participant"
	RoleOrganizer   UserRole = "organizer"
	RoleAdmin       UserRole = "admin"
)

type ContestStatus string

const (
	ContestDraft     ContestStatus = "draft"
	ContestPublished ContestStatus = "published"
)

type SubmissionState string

const (
	SubmissionQueued     SubmissionState = "queued"
	SubmissionProcessing SubmissionState = "processing"
	SubmissionFinished   SubmissionState = "finished"
	SubmissionFailed     SubmissionState = "failed"
)

// ProblemJudgeConfig contains only the fields a worker needs to judge a
// submission. Statements and organizer-facing fields stay outside the hot path.
type ProblemJudgeConfig struct {
	ID            uuid.UUID
	ContestID     uuid.UUID
	TimeLimitMS   int
	MemoryLimitMB int64
	OutputLimitKB int64
	CheckerType   string
}

// StoredTestCase is PostgreSQL metadata for immutable input/output objects in
// R2. Hashes are lowercase hexadecimal SHA-256 values.
type StoredTestCase struct {
	ID           uuid.UUID
	ProblemID    uuid.UUID
	Position     int
	IsSample     bool
	Points       int
	InputKey     string
	OutputKey    string
	InputSize    int64
	OutputSize   int64
	InputSHA256  string
	OutputSHA256 string
	CreatedAt    time.Time
}

type SubmissionRecord struct {
	ID              uuid.UUID
	UserID          uuid.UUID
	ProblemID       uuid.UUID
	Language        string
	SourceCode      []byte
	State           SubmissionState
	Verdict         *string
	ExecutionTimeMS *int64
	MemoryUsedKB    *int64
	FailedTest      *int
	CompilerOutput  string
	CreatedAt       time.Time
	StartedAt       *time.Time
	FinishedAt      *time.Time
}
