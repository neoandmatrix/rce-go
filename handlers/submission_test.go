package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"rce/types"
)

type mockExecutor struct {
	calls int32
	resp  types.SubmissionResponse
}

func (m *mockExecutor) Execute(req types.SubmissionRequest) types.SubmissionResponse {
	atomic.AddInt32(&m.calls, 1)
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
		resp: types.SubmissionResponse{
			Status:        "Accepted",
			Stdout:        "out",
			Stderr:        "",
			ExecutionTime: 0.123,
		},
	}
	h := NewSubmissionHandler(m)

	body, _ := json.Marshal(types.SubmissionRequest{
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
	if atomic.LoadInt32(&m.calls) != 1 {
		t.Fatalf("expected executor to be called once, got %d", atomic.LoadInt32(&m.calls))
	}

	var got types.SubmissionResponse
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Status != "Accepted" || got.Stdout != "out" {
		t.Fatalf("unexpected response: %+v", got)
	}
}
