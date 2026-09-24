package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"rce/internal/models"
)

type mockExecutor struct {
	calls       atomic.Int32
	resp        models.SubmissionResponse
	hadDeadline atomic.Bool
}

func (m *mockExecutor) Execute(ctx context.Context, req models.SubmissionRequest) models.SubmissionResponse {
	m.calls.Add(1)
	_, ok := ctx.Deadline()
	m.hadDeadline.Store(ok)
	return m.resp
}

func TestHandleSubmit_MethodNotAllowed(t *testing.T) {
	h := NewSubmissionHandler(&mockExecutor{})
	r := httptest.NewRequest(http.MethodGet, "/submit", nil)
	w := httptest.NewRecorder()

	h.HandleSubmit(w, r)

	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected %d, got %d", http.StatusMethodNotAllowed, w.Code)
	}
}

func TestHandleSubmit_BadJSON(t *testing.T) {
	h := NewSubmissionHandler(&mockExecutor{})
	r := httptest.NewRequest(http.MethodPost, "/submit", bytes.NewBufferString("{not-json"))
	w := httptest.NewRecorder()

	h.HandleSubmit(w, r)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected %d, got %d", http.StatusBadRequest, w.Code)
	}
}

func TestHandleSubmit_OK_ExecutesAndReturnsJSON(t *testing.T) {
	m := &mockExecutor{
		resp: models.SubmissionResponse{
			Status:        "Accepted",
			Stdout:        "out",
			Stderr:        "",
			ExecutionTime: 0.123,
		},
	}
	h := NewSubmissionHandler(m)

	body, _ := json.Marshal(models.SubmissionRequest{
		Language:    "go",
		SourceCode:  "ZHVtbXk=", // "dummy"
		Stdin:       "",
		MemoryLimit: 64,
		TimeLimit:   1,
	})
	r := httptest.NewRequest(http.MethodPost, "/submit", bytes.NewReader(body))
	w := httptest.NewRecorder()

	h.HandleSubmit(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("expected %d, got %d", http.StatusOK, w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected Content-Type application/json, got %q", ct)
	}
	if m.calls.Load() != 1 {
		t.Fatalf("expected executor to be called once, got %d", m.calls.Load())
	}
	if !m.hadDeadline.Load() {
		t.Fatal("expected bounded submission context")
	}

	var got models.SubmissionResponse
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Status != "Accepted" || got.Stdout != "out" {
		t.Fatalf("unexpected response: %+v", got)
	}
}
