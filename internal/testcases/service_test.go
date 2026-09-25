package testcases

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/google/uuid"

	"rce/internal/models"
)

type fakeRepository struct {
	items     map[uuid.UUID]models.StoredTestCase
	createErr error
	deleteErr error
}

func (r *fakeRepository) CreateTestCase(ctx context.Context, tc models.StoredTestCase) error {
	if r.createErr != nil {
		return r.createErr
	}
	if r.items == nil {
		r.items = make(map[uuid.UUID]models.StoredTestCase)
	}
	r.items[tc.ID] = tc
	return nil
}
func (r *fakeRepository) GetTestCase(ctx context.Context, id uuid.UUID) (models.StoredTestCase, error) {
	tc, ok := r.items[id]
	if !ok {
		return models.StoredTestCase{}, errors.New("not found")
	}
	return tc, nil
}
func (r *fakeRepository) ListTestCases(ctx context.Context, problemID uuid.UUID) ([]models.StoredTestCase, error) {
	var result []models.StoredTestCase
	for _, tc := range r.items {
		if tc.ProblemID == problemID {
			result = append(result, tc)
		}
	}
	return result, nil
}
func (r *fakeRepository) DeleteTestCase(ctx context.Context, id uuid.UUID) (models.StoredTestCase, error) {
	if r.deleteErr != nil {
		return models.StoredTestCase{}, r.deleteErr
	}
	tc, ok := r.items[id]
	if !ok {
		return models.StoredTestCase{}, errors.New("not found")
	}
	delete(r.items, id)
	return tc, nil
}

type fakeBlobStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	putErr  map[string]error
}

func (s *fakeBlobStore) Put(ctx context.Context, key string, body io.Reader, size int64, hash string) error {
	if err := s.putErr[keySuffix(key)]; err != nil {
		return err
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.objects == nil {
		s.objects = make(map[string][]byte)
	}
	s.objects[key] = data
	return nil
}
func (s *fakeBlobStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[key]
	if !ok {
		return nil, errors.New("not found")
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
func (s *fakeBlobStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return nil
}

type fakeCache struct{ blobs *fakeBlobStore }

func (c fakeCache) Open(ctx context.Context, key, hash string, size int64) (io.ReadCloser, error) {
	return c.blobs.Get(ctx, key)
}

func TestServiceCreateAndOpenForJudge(t *testing.T) {
	repo := &fakeRepository{}
	blobs := &fakeBlobStore{}
	service, _ := NewService(repo, blobs, fakeCache{blobs}, 1024)
	problemID := uuid.New()

	created, err := service.Create(context.Background(), Upload{
		ProblemID: problemID,
		Position:  1,
		Input:     bytes.NewBufferString("1 2\n"),
		Output:    bytes.NewBufferString("3\n"),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.InputSHA256 == "" || created.OutputSHA256 == "" || created.InputSize != 4 || created.OutputSize != 2 {
		t.Fatalf("invalid metadata: %+v", created)
	}
	if created.InputKey != "tests/"+problemID.String()+"/"+created.ID.String()+".in" {
		t.Fatalf("unexpected server-generated key %q", created.InputKey)
	}

	opened, err := service.OpenForJudge(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("OpenForJudge: %v", err)
	}
	defer opened.Close()
	input, _ := io.ReadAll(opened.Input)
	output, _ := io.ReadAll(opened.ExpectedOutput)
	if string(input) != "1 2\n" || string(output) != "3\n" {
		t.Fatalf("opened input/output = %q/%q", input, output)
	}
}

func TestServiceCompensatesWhenMetadataInsertFails(t *testing.T) {
	repo := &fakeRepository{createErr: errors.New("database unavailable")}
	blobs := &fakeBlobStore{}
	service, _ := NewService(repo, blobs, fakeCache{blobs}, 1024)

	_, err := service.Create(context.Background(), Upload{
		ProblemID: uuid.New(), Position: 1,
		Input: bytes.NewBufferString("in"), Output: bytes.NewBufferString("out"),
	})
	if err == nil {
		t.Fatal("expected create error")
	}
	if len(blobs.objects) != 0 {
		t.Fatalf("orphaned blobs after database failure: %v", blobs.objects)
	}
}

func TestServiceRejectsOversizedBlobBeforeUpload(t *testing.T) {
	repo := &fakeRepository{}
	blobs := &fakeBlobStore{}
	service, _ := NewService(repo, blobs, fakeCache{blobs}, 3)
	_, err := service.Create(context.Background(), Upload{
		ProblemID: uuid.New(), Position: 1,
		Input: bytes.NewBufferString("four"), Output: bytes.NewBufferString("ok"),
	})
	if err == nil {
		t.Fatal("expected oversized input error")
	}
	if len(blobs.objects) != 0 {
		t.Fatal("oversized input should not reach blob storage")
	}
}

func keySuffix(key string) string {
	if len(key) >= 4 {
		return key[len(key)-4:]
	}
	return key
}
