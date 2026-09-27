package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"rce/internal/models"
)

var (
	ErrStateConflict = errors.New("submission state conflict")
	ErrNotFound      = errors.New("not found")
	// ErrInvalidReference means an insert referenced a user or problem that
	// does not exist (foreign-key violation).
	ErrInvalidReference = errors.New("referenced row does not exist")
)

// notFound maps pgx.ErrNoRows to ErrNotFound so callers need not import pgx.
func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

type DBTX interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type Repository struct {
	db DBTX
}

func NewRepository(db DBTX) *Repository {
	return &Repository{db: db}
}

func (r *Repository) CreateTestCase(ctx context.Context, tc models.StoredTestCase) error {
	_, err := r.db.Exec(ctx, `INSERT INTO test_cases (
		id, problem_id, position, is_sample, points,
		input_key, output_key, input_size, output_size, input_sha256, output_sha256
	) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		tc.ID, tc.ProblemID, tc.Position, tc.IsSample, tc.Points,
		tc.InputKey, tc.OutputKey, tc.InputSize, tc.OutputSize, tc.InputSHA256, tc.OutputSHA256)
	if err != nil {
		return fmt.Errorf("insert test case: %w", err)
	}
	return nil
}

func (r *Repository) GetTestCase(ctx context.Context, id uuid.UUID) (models.StoredTestCase, error) {
	return scanTestCase(r.db.QueryRow(ctx, `SELECT id, problem_id, position, is_sample, points,
		input_key, output_key, input_size, output_size, input_sha256, output_sha256, created_at
		FROM test_cases WHERE id=$1`, id))
}

func (r *Repository) ListTestCases(ctx context.Context, problemID uuid.UUID) ([]models.StoredTestCase, error) {
	rows, err := r.db.Query(ctx, `SELECT id, problem_id, position, is_sample, points,
		input_key, output_key, input_size, output_size, input_sha256, output_sha256, created_at
		FROM test_cases WHERE problem_id=$1 ORDER BY position`, problemID)
	if err != nil {
		return nil, fmt.Errorf("query test cases: %w", err)
	}
	defer rows.Close()

	result := make([]models.StoredTestCase, 0)
	for rows.Next() {
		tc, err := scanTestCase(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, tc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate test cases: %w", err)
	}
	return result, nil
}

func (r *Repository) DeleteTestCase(ctx context.Context, id uuid.UUID) (models.StoredTestCase, error) {
	return scanTestCase(r.db.QueryRow(ctx, `DELETE FROM test_cases WHERE id=$1
		RETURNING id, problem_id, position, is_sample, points, input_key, output_key,
		input_size, output_size, input_sha256, output_sha256, created_at`, id))
}

func scanTestCase(row interface{ Scan(...any) error }) (models.StoredTestCase, error) {
	var tc models.StoredTestCase
	err := row.Scan(&tc.ID, &tc.ProblemID, &tc.Position, &tc.IsSample, &tc.Points,
		&tc.InputKey, &tc.OutputKey, &tc.InputSize, &tc.OutputSize,
		&tc.InputSHA256, &tc.OutputSHA256, &tc.CreatedAt)
	if err != nil {
		return models.StoredTestCase{}, fmt.Errorf("scan test case: %w", err)
	}
	return tc, nil
}

func (r *Repository) GetProblemJudgeConfig(ctx context.Context, id uuid.UUID) (models.ProblemJudgeConfig, error) {
	var problem models.ProblemJudgeConfig
	err := r.db.QueryRow(ctx, `SELECT id, contest_id, time_limit_ms, memory_limit_mb,
		output_limit_kb, checker_type FROM problems WHERE id=$1`, id).Scan(
		&problem.ID, &problem.ContestID, &problem.TimeLimitMS, &problem.MemoryLimitMB,
		&problem.OutputLimitKB, &problem.CheckerType)
	if err != nil {
		return models.ProblemJudgeConfig{}, fmt.Errorf("get problem judge config: %w", notFound(err))
	}
	return problem, nil
}

func (r *Repository) CreateSubmission(ctx context.Context, submission models.SubmissionRecord) error {
	_, err := r.db.Exec(ctx, `INSERT INTO submissions
		(id, user_id, problem_id, language, source_code, state)
		VALUES ($1,$2,$3,$4,$5,$6)`, submission.ID, submission.UserID,
		submission.ProblemID, submission.Language, submission.SourceCode, submission.State)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" { // foreign_key_violation
			return fmt.Errorf("insert submission: %w: %s", ErrInvalidReference, pgErr.ConstraintName)
		}
		return fmt.Errorf("insert submission: %w", err)
	}
	return nil
}

func (r *Repository) GetSubmission(ctx context.Context, id uuid.UUID) (models.SubmissionRecord, error) {
	var s models.SubmissionRecord
	err := r.db.QueryRow(ctx, `SELECT id, user_id, problem_id, language, source_code, state,
		verdict, execution_time_ms, memory_used_kb, failed_test, compiler_output,
		created_at, started_at, finished_at FROM submissions WHERE id=$1`, id).Scan(
		&s.ID, &s.UserID, &s.ProblemID, &s.Language, &s.SourceCode, &s.State,
		&s.Verdict, &s.ExecutionTimeMS, &s.MemoryUsedKB, &s.FailedTest, &s.CompilerOutput,
		&s.CreatedAt, &s.StartedAt, &s.FinishedAt)
	if err != nil {
		return models.SubmissionRecord{}, fmt.Errorf("get submission: %w", notFound(err))
	}
	return s, nil
}

// ClaimSubmission atomically transitions a submission to processing. It is safe
// when a queue redelivers the same job: only one worker receives a successful
// claim. A row already in processing is reclaimable only once its started_at is
// older than staleBefore, which recovers submissions whose worker crashed
// mid-judge without letting a live worker's job be stolen.
func (r *Repository) ClaimSubmission(ctx context.Context, id uuid.UUID, startedAt, staleBefore time.Time) error {
	tag, err := r.db.Exec(ctx, `UPDATE submissions SET state='processing', started_at=$2
		WHERE id=$1 AND (state='queued' OR (state='processing' AND started_at < $3))`,
		id, startedAt, staleBefore)
	if err != nil {
		return fmt.Errorf("claim submission: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrStateConflict
	}
	return nil
}

// ReleaseSubmission returns a claimed submission to the queue after a transient
// failure so the next delivery can claim it immediately.
func (r *Repository) ReleaseSubmission(ctx context.Context, id uuid.UUID) error {
	tag, err := r.db.Exec(ctx, `UPDATE submissions SET state='queued', started_at=NULL
		WHERE id=$1 AND state='processing'`, id)
	if err != nil {
		return fmt.Errorf("release submission: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrStateConflict
	}
	return nil
}

// ListStaleSubmissions returns submissions that should already be finished but
// may have no live queue task: queued before queuedBefore (e.g. the enqueue
// after the insert failed) or processing since before processingBefore (the
// worker died). Oldest first, so a backlog drains in submission order.
func (r *Repository) ListStaleSubmissions(ctx context.Context, queuedBefore, processingBefore time.Time, limit int) ([]uuid.UUID, error) {
	rows, err := r.db.Query(ctx, `SELECT id FROM submissions
		WHERE (state='queued' AND created_at < $1)
		   OR (state='processing' AND started_at < $2)
		ORDER BY created_at LIMIT $3`, queuedBefore, processingBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("query stale submissions: %w", err)
	}
	defer rows.Close()
	ids := make([]uuid.UUID, 0)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan stale submission: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stale submissions: %w", err)
	}
	return ids, nil
}

type SubmissionCompletion struct {
	State           models.SubmissionState
	Verdict         string
	ExecutionTimeMS int64
	MemoryUsedKB    int64
	FailedTest      *int
	CompilerOutput  string
	FinishedAt      time.Time
}

func (r *Repository) CompleteSubmission(ctx context.Context, id uuid.UUID, result SubmissionCompletion) error {
	if result.State != models.SubmissionFinished && result.State != models.SubmissionFailed {
		return fmt.Errorf("complete submission: invalid final state %q", result.State)
	}
	tag, err := r.db.Exec(ctx, `UPDATE submissions SET state=$2, verdict=$3,
		execution_time_ms=$4, memory_used_kb=$5, failed_test=$6, compiler_output=$7,
		finished_at=$8 WHERE id=$1 AND state='processing'`, id, result.State,
		result.Verdict, result.ExecutionTimeMS, result.MemoryUsedKB, result.FailedTest,
		result.CompilerOutput, result.FinishedAt)
	if err != nil {
		return fmt.Errorf("complete submission: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrStateConflict
	}
	return nil
}
