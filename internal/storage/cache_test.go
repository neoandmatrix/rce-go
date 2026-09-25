package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type memoryStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	gets    int
}

func (s *memoryStore) Put(ctx context.Context, key string, body io.Reader, size int64, hash string) error {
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
func (s *memoryStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	data, ok := s.objects[key]
	if !ok {
		return nil, fmt.Errorf("not found")
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
func (s *memoryStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return nil
}

func TestLocalCacheFetchesOnceAndRepairsCorruption(t *testing.T) {
	data := []byte("hidden testcase")
	hash := digest(data)
	store := &memoryStore{objects: map[string][]byte{"tests/a": data}}
	root := t.TempDir()
	cache, err := NewLocalCache(root, 1024, store)
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		reader, err := cache.Open(context.Background(), "tests/a", hash, int64(len(data)))
		if err != nil {
			t.Fatalf("Open %d: %v", i, err)
		}
		got, _ := io.ReadAll(reader)
		reader.Close()
		if !bytes.Equal(got, data) {
			t.Fatalf("cached data = %q", got)
		}
	}
	if store.gets != 1 {
		t.Fatalf("store gets = %d, want 1", store.gets)
	}

	cachePath := filepath.Join(root, hash+".blob")
	if err := os.WriteFile(cachePath, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := cache.Open(context.Background(), "tests/a", hash, int64(len(data)))
	if err != nil {
		t.Fatalf("repair Open: %v", err)
	}
	reader.Close()
	if store.gets != 2 {
		t.Fatalf("store gets after corruption = %d, want 2", store.gets)
	}
}

func TestLocalCacheRejectsChecksumMismatch(t *testing.T) {
	data := []byte("actual")
	store := &memoryStore{objects: map[string][]byte{"tests/a": data}}
	cache, _ := NewLocalCache(t.TempDir(), 1024, store)
	errHash := digest([]byte("expected"))
	if _, err := cache.Open(context.Background(), "tests/a", errHash, int64(len(data))); err == nil {
		t.Fatal("expected checksum mismatch")
	}
}

func TestLocalCacheEvictsOldestBlob(t *testing.T) {
	one, two := []byte("1111"), []byte("2222")
	oneHash, twoHash := digest(one), digest(two)
	root := t.TempDir()
	store := &memoryStore{objects: map[string][]byte{"tests/one": one, "tests/two": two}}
	cache, _ := NewLocalCache(root, 6, store)

	r, err := cache.Open(context.Background(), "tests/one", oneHash, 4)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(filepath.Join(root, oneHash+".blob"), old, old)

	r, err = cache.Open(context.Background(), "tests/two", twoHash, 4)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if _, err := os.Stat(filepath.Join(root, oneHash+".blob")); !os.IsNotExist(err) {
		t.Fatalf("oldest cache entry was not evicted: %v", err)
	}
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
