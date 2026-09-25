package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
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
	mock.ExpectExec("UPDATE submissions SET state='processing'").WithArgs(id, started).
		WillReturnResult(pgxmock.NewResult("UPDATE", 0))

	err := repo.ClaimSubmission(context.Background(), id, started)
	if !errors.Is(err, ErrStateConflict) {
		t.Fatalf("ClaimSubmission error = %v, want ErrStateConflict", err)
	}
}

func strings64(value string) string {
	result := ""
	for len(result) < 64 {
		result += value
	}
	return result[:64]
}
