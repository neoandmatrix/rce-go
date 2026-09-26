package testcases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/google/uuid"

	"rce/internal/models"
	"rce/internal/storage"
)

const cleanupTimeout = 10 * time.Second

type Repository interface {
	CreateTestCase(context.Context, models.StoredTestCase) error
	GetTestCase(context.Context, uuid.UUID) (models.StoredTestCase, error)
	ListTestCases(context.Context, uuid.UUID) ([]models.StoredTestCase, error)
	DeleteTestCase(context.Context, uuid.UUID) (models.StoredTestCase, error)
}

type Service struct {
	repository   Repository
	blobs        storage.BlobStore
	cache        storage.BlobCache
	maxBlobBytes int64
}

func NewService(repository Repository, blobs storage.BlobStore, cache storage.BlobCache, maxBlobBytes int64) (*Service, error) {
	if repository == nil || blobs == nil || cache == nil {
		return nil, fmt.Errorf("test-case repository, blob store, and cache are required")
	}
	if maxBlobBytes <= 0 {
		return nil, fmt.Errorf("max test-case blob bytes must be positive")
	}
	return &Service{repository: repository, blobs: blobs, cache: cache, maxBlobBytes: maxBlobBytes}, nil
}

type Upload struct {
	ProblemID uuid.UUID
	Position  int
	IsSample  bool
	Points    int
	Input     io.Reader
	Output    io.Reader
}

func (s *Service) Create(ctx context.Context, upload Upload) (models.StoredTestCase, error) {
	if upload.ProblemID == uuid.Nil || upload.Position < 1 || upload.Points < 0 || upload.Input == nil || upload.Output == nil {
		return models.StoredTestCase{}, fmt.Errorf("invalid test-case upload metadata")
	}
	input, err := stage(upload.Input, s.maxBlobBytes)
	if err != nil {
		return models.StoredTestCase{}, fmt.Errorf("stage test input: %w", err)
	}
	defer input.remove()
	output, err := stage(upload.Output, s.maxBlobBytes)
	if err != nil {
		return models.StoredTestCase{}, fmt.Errorf("stage expected output: %w", err)
	}
	defer output.remove()

	testID := uuid.New()
	prefix := fmt.Sprintf("tests/%s/%s", upload.ProblemID, testID)
	metadata := models.StoredTestCase{
		ID:           testID,
		ProblemID:    upload.ProblemID,
		Position:     upload.Position,
		IsSample:     upload.IsSample,
		Points:       upload.Points,
		InputKey:     prefix + ".in",
		OutputKey:    prefix + ".out",
		InputSize:    input.size,
		OutputSize:   output.size,
		InputSHA256:  input.sha256,
		OutputSHA256: output.sha256,
	}

	if err := s.putStaged(ctx, metadata.InputKey, input); err != nil {
		return models.StoredTestCase{}, fmt.Errorf("store test input: %w", err)
	}
	if err := s.putStaged(ctx, metadata.OutputKey, output); err != nil {
		cleanupErr := s.cleanupObjects(metadata.InputKey)
		return models.StoredTestCase{}, errors.Join(fmt.Errorf("store expected output: %w", err), cleanupErr)
	}
	if err := s.repository.CreateTestCase(ctx, metadata); err != nil {
		cleanupErr := s.cleanupObjects(metadata.InputKey, metadata.OutputKey)
		return models.StoredTestCase{}, errors.Join(err, cleanupErr)
	}
	return metadata, nil
}

func (s *Service) putStaged(ctx context.Context, key string, blob stagedBlob) error {
	file, err := os.Open(blob.path)
	if err != nil {
		return err
	}
	defer file.Close()
	return s.blobs.Put(ctx, key, file, blob.size, blob.sha256)
}

// OpenForJudge loads metadata from PostgreSQL and opens checksum-verified local
// copies of input and expected output. Expected output remains worker-side.
func (s *Service) OpenForJudge(ctx context.Context, id uuid.UUID) (OpenedTestCase, error) {
	metadata, err := s.repository.GetTestCase(ctx, id)
	if err != nil {
		return OpenedTestCase{}, err
	}
	return s.Open(ctx, metadata)
}

// Open opens checksum-verified local copies of a test case whose metadata the
// caller already loaded (e.g. from ListTestCases), avoiding a query per case.
func (s *Service) Open(ctx context.Context, metadata models.StoredTestCase) (OpenedTestCase, error) {
	input, err := s.cache.Open(ctx, metadata.InputKey, metadata.InputSHA256, metadata.InputSize)
	if err != nil {
		return OpenedTestCase{}, fmt.Errorf("open test input: %w", err)
	}
	output, err := s.cache.Open(ctx, metadata.OutputKey, metadata.OutputSHA256, metadata.OutputSize)
	if err != nil {
		input.Close()
		return OpenedTestCase{}, fmt.Errorf("open expected output: %w", err)
	}
	return OpenedTestCase{Metadata: metadata, Input: input, ExpectedOutput: output}, nil
}

func (s *Service) List(ctx context.Context, problemID uuid.UUID) ([]models.StoredTestCase, error) {
	return s.repository.ListTestCases(ctx, problemID)
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	metadata, err := s.repository.DeleteTestCase(ctx, id)
	if err != nil {
		return err
	}
	// Metadata is deleted first so workers can no longer discover the case. R2
	// lifecycle/orphan sweeps are the backstop if object cleanup fails.
	return s.cleanupObjects(metadata.InputKey, metadata.OutputKey)
}

func (s *Service) cleanupObjects(keys ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	var result error
	for _, key := range keys {
		if err := s.blobs.Delete(ctx, key); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

type OpenedTestCase struct {
	Metadata       models.StoredTestCase
	Input          io.ReadCloser
	ExpectedOutput io.ReadCloser
}

func (t *OpenedTestCase) Close() error {
	return errors.Join(t.Input.Close(), t.ExpectedOutput.Close())
}

type stagedBlob struct {
	path   string
	size   int64
	sha256 string
}

func stage(reader io.Reader, maxBytes int64) (stagedBlob, error) {
	file, err := os.CreateTemp("", "gojudge-testcase-*")
	if err != nil {
		return stagedBlob{}, err
	}
	path := file.Name()
	removeOnError := true
	defer func() {
		file.Close()
		if removeOnError {
			os.Remove(path)
		}
	}()

	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return stagedBlob{}, err
	}
	if written > maxBytes {
		return stagedBlob{}, fmt.Errorf("blob exceeds %d bytes", maxBytes)
	}
	if err := file.Chmod(0o600); err != nil {
		return stagedBlob{}, err
	}
	if err := file.Sync(); err != nil {
		return stagedBlob{}, err
	}
	if err := file.Close(); err != nil {
		return stagedBlob{}, err
	}
	removeOnError = false
	return stagedBlob{path: path, size: written, sha256: hex.EncodeToString(hash.Sum(nil))}, nil
}

func (b stagedBlob) remove() {
	_ = os.Remove(b.path)
}
