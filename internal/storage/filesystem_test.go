package storage

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestFSStoreRoundTripAndTraversalRejection(t *testing.T) {
	store, err := NewFSStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const key = "tests/problem/test.in"
	const body = "1 2\n"
	if err := store.Put(context.Background(), key, strings.NewReader(body), int64(len(body)), "unused"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	reader, err := store.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, _ := io.ReadAll(reader)
	reader.Close()
	if string(got) != body {
		t.Fatalf("body = %q, want %q", got, body)
	}
	if err := store.Delete(context.Background(), key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for _, invalid := range []string{"../secret", "/absolute", "tests/../secret", `tests\\secret`} {
		if _, err := store.Get(context.Background(), invalid); err == nil {
			t.Fatalf("Get(%q) unexpectedly succeeded", invalid)
		}
	}
}

func TestFSStoreRejectsSizeMismatch(t *testing.T) {
	store, _ := NewFSStore(t.TempDir())
	if err := store.Put(context.Background(), "tests/a", strings.NewReader("abc"), 2, "unused"); err == nil {
		t.Fatal("expected size mismatch")
	}
}
