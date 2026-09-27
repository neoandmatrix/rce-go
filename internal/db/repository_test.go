package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	pgxmock "github.com/pashagolub/pgxmock/v4"

	"rce/internal/models"
)

func TestCreateAndListTestCases(t *testing.T) {
	mock, err := pgxmock.NewPool()
	if err != nil {
		t.Fatal(err)
	}
	defer mock.Close()
	repo := NewRepository(mock)
	problemID := uuid.New()
	testID := uuid.New()
	tc := models.StoredTestCase{
		ID: testID, ProblemID: problemID, Position: 1,
		InputKey: "tests/in", OutputKey: "tests/out",
		InputSize: 2, OutputSize: 2,
		InputSHA256: strings64("a"), OutputSHA256: strings64("b"),
	}

	mock.ExpectExec("INSERT INTO test_cases").WithArgs(
		tc.ID, tc.ProblemID, tc.Position, tc.IsSample, tc.Points,
		tc.InputKey, tc.OutputKey, tc.InputSize, tc.OutputSize, tc.InputSHA256, tc.OutputSHA256,
	).WillReturnResult(pgxmock.NewResult("INSERT", 1))
	if err := repo.CreateTestCase(context.Background(), tc); err != nil {
		t.Fatalf("CreateTestCase: %v", err)
	}

	now := time.Now()
	mock.ExpectQuery("SELECT id, problem_id, position").WithArgs(problemID).WillReturnRows(
		pgxmock.NewRows([]string{"id", "problem_id", "position", "is_sample", "points", "input_key", "output_key", "input_size", "output_size", "input_sha256", "output_sha256", "created_at"}).
			AddRow(testID, problemID, 1, false, 0, "tests/in", "tests/out", int64(2), int64(2), strings64("a"), strings64("b"), now),
	)
	got, err := repo.ListTestCases(context.Background(), problemID)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if len(got) != 1 || got[0].ID != testID {
		t.Fatalf("ListTestCases = %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestClaimSubmissionStateConflict(t *testing.T) {
	mock, _ := pgxmock.NewPool()
	defer mock.Close()
	repo := NewRepository(mock)
	id := uuid.New()
	started := time.Now()
	stale := started.Add(-time.Hour)
	mock.ExpectExec("UPDATE submissions SET state='processing'").WithArgs(id, started, stale).
		WillReturnResult(pgxmock.NewResult("UPDATE", 0))

	err := repo.ClaimSubmission(context.Background(), id, started, stale)
	if !errors.Is(err, ErrStateConflict) {
		t.Fatalf("ClaimSubmission error = %v, want ErrStateConflict", err)
	}
}

func TestReleaseSubmission(t *testing.T) {
	mock, _ := pgxmock.NewPool()
	defer mock.Close()
	repo := NewRepository(mock)
	id := uuid.New()
	mock.ExpectExec("UPDATE submissions SET state='queued', started_at=NULL").WithArgs(id).
		WillReturnResult(pgxmock.NewResult("UPDATE", 1))
	mock.ExpectExec("UPDATE submissions SET state='queued', started_at=NULL").WithArgs(id).
		WillReturnResult(pgxmock.NewResult("UPDATE", 0))

	if err := repo.ReleaseSubmission(context.Background(), id); err != nil {
		t.Fatalf("ReleaseSubmission: %v", err)
	}
	if err := repo.ReleaseSubmission(context.Background(), id); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("second release error = %v, want ErrStateConflict", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestListStaleSubmissions(t *testing.T) {
	mock, _ := pgxmock.NewPool()
	defer mock.Close()
	repo := NewRepository(mock)
	queuedBefore := time.Now().Add(-2 * time.Minute)
	processingBefore := time.Now().Add(-11 * time.Minute)
	a, b := uuid.New(), uuid.New()
	mock.ExpectQuery("SELECT id FROM submissions").WithArgs(queuedBefore, processingBefore, 100).
		WillReturnRows(pgxmock.NewRows([]string{"id"}).AddRow(a).AddRow(b))

	ids, err := repo.ListStaleSubmissions(context.Background(), queuedBefore, processingBefore, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != a || ids[1] != b {
		t.Fatalf("ids = %v", ids)
	}
}

func TestGetSubmissionNotFound(t *testing.T) {
	mock, _ := pgxmock.NewPool()
	defer mock.Close()
	repo := NewRepository(mock)
	id := uuid.New()
	mock.ExpectQuery("SELECT id, user_id, problem_id").WithArgs(id).WillReturnError(pgx.ErrNoRows)

	if _, err := repo.GetSubmission(context.Background(), id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestCreateSubmissionForeignKeyViolation(t *testing.T) {
	mock, _ := pgxmock.NewPool()
	defer mock.Close()
	repo := NewRepository(mock)
	mock.ExpectExec("INSERT INTO submissions").
		WithArgs(pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg()).
		WillReturnError(&pgconn.PgError{Code: "23503", ConstraintName: "submissions_problem_id_fkey"})

	err := repo.CreateSubmission(context.Background(), models.SubmissionRecord{ID: uuid.New()})
	if !errors.Is(err, ErrInvalidReference) {
		t.Fatalf("err = %v, want ErrInvalidReference", err)
	}
}

func strings64(value string) string {
	result := ""
	for len(result) < 64 {
		result += value
	}
	return result[:64]
}
