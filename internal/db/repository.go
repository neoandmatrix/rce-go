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

var ErrStateConflict = errors.New("submission state conflict")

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
		return models.ProblemJudgeConfig{}, fmt.Errorf("get problem judge config: %w", err)
	}
	return problem, nil
}

func (r *Repository) CreateSubmission(ctx context.Context, submission models.SubmissionRecord) error {
	_, err := r.db.Exec(ctx, `INSERT INTO submissions
		(id, user_id, problem_id, language, source_code, state)
		VALUES ($1,$2,$3,$4,$5,$6)`, submission.ID, submission.UserID,
		submission.ProblemID, submission.Language, submission.SourceCode, submission.State)
	if err != nil {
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
		return models.SubmissionRecord{}, fmt.Errorf("get submission: %w", err)
	}
	return s, nil
}

// ClaimSubmission atomically transitions queued -> processing. It is safe when
// a queue redelivers the same job: only one worker receives a successful claim.
func (r *Repository) ClaimSubmission(ctx context.Context, id uuid.UUID, startedAt time.Time) error {
	tag, err := r.db.Exec(ctx, `UPDATE submissions SET state='processing', started_at=$2
		WHERE id=$1 AND state='queued'`, id, startedAt)
	if err != nil {
		return fmt.Errorf("claim submission: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrStateConflict
	}
	return nil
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
