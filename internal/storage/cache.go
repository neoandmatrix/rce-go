package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// BlobCache returns a locally readable, integrity-checked copy of an object.
type BlobCache interface {
	Open(ctx context.Context, key, sha256Hex string, size int64) (io.ReadCloser, error)
}

type LocalCache struct {
	root     string
	maxBytes int64
	store    BlobStore
	fetches  singleflight.Group
	mu       sync.Mutex // serializes publication and eviction
}

func NewLocalCache(root string, maxBytes int64, store BlobStore) (*LocalCache, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("cache max bytes must be positive")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve cache root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("create cache root: %w", err)
	}
	return &LocalCache{root: abs, maxBytes: maxBytes, store: store}, nil
}

func (c *LocalCache) Open(ctx context.Context, key, sha256Hex string, size int64) (io.ReadCloser, error) {
	if err := validateDigest(sha256Hex); err != nil {
		return nil, err
	}
	if size < 0 || size > c.maxBytes {
		return nil, fmt.Errorf("blob size %d does not fit cache capacity %d", size, c.maxBytes)
	}
	cachePath := filepath.Join(c.root, sha256Hex+".blob")
	if ok, err := verifyFile(cachePath, sha256Hex, size); err == nil && ok {
		now := time.Now()
		_ = os.Chtimes(cachePath, now, now)
		return os.Open(cachePath)
	}

	_, err, _ := c.fetches.Do(sha256Hex, func() (any, error) {
		if ok, err := verifyFile(cachePath, sha256Hex, size); err == nil && ok {
			return nil, nil
		}
		return nil, c.download(ctx, key, cachePath, sha256Hex, size)
	})
	if err != nil {
		return nil, err
	}
	return os.Open(cachePath)
}

func (c *LocalCache) download(ctx context.Context, key, target, expectedHash string, expectedSize int64) error {
	body, err := c.store.Get(ctx, key)
	if err != nil {
		return err
	}
	defer body.Close()

	temp, err := os.CreateTemp(c.root, ".download-*")
	if err != nil {
		return fmt.Errorf("create cache temporary file: %w", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	defer temp.Close()

	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(temp, hash), io.LimitReader(body, expectedSize+1))
	if err != nil {
		return fmt.Errorf("download blob %q: %w", key, err)
	}
	if written != expectedSize {
		return fmt.Errorf("blob %q size mismatch: got %d, expected %d", key, written, expectedSize)
	}
	actualHash := hex.EncodeToString(hash.Sum(nil))
	if actualHash != expectedHash {
		return fmt.Errorf("blob %q checksum mismatch: got %s, expected %s", key, actualHash, expectedHash)
	}
	if err := temp.Chmod(0o600); err != nil {
		return fmt.Errorf("secure cached blob: %w", err)
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("sync cached blob: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close cached blob: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.Rename(tempName, target); err != nil {
		return fmt.Errorf("publish cached blob: %w", err)
	}
	return c.evictLocked(target)
}

func (c *LocalCache) evictLocked(keep string) error {
	entries, err := os.ReadDir(c.root)
	if err != nil {
		return fmt.Errorf("read cache directory: %w", err)
	}
	type candidate struct {
		path    string
		size    int64
		modTime time.Time
	}
	var total int64
	var files []candidate
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".blob" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat cache entry: %w", err)
		}
		item := candidate{path: filepath.Join(c.root, entry.Name()), size: info.Size(), modTime: info.ModTime()}
		total += item.size
		files = append(files, item)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, file := range files {
		if total <= c.maxBytes {
			break
		}
		if file.path == keep {
			continue
		}
		if err := os.Remove(file.path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("evict cached blob: %w", err)
		}
		total -= file.size
	}
	return nil
}

func validateDigest(value string) error {
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != sha256.Size || value != fmt.Sprintf("%x", decoded) {
		return fmt.Errorf("invalid lowercase SHA-256 digest")
	}
	return nil
}

func verifyFile(path, expectedHash string, expectedSize int64) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() != expectedSize {
		return false, err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return false, err
	}
	return hex.EncodeToString(hash.Sum(nil)) == expectedHash, nil
}
