package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"rce/internal/models"
)

type mockJudger struct {
	calls       int
	resp        models.JudgeResult
	hadDeadline bool
}

func (m *mockJudger) Judge(ctx context.Context, req models.JudgeRequest) models.JudgeResult {
	m.calls++
	_, m.hadDeadline = ctx.Deadline()
	return m.resp
}

func validJudgeRequest(language string) models.JudgeRequest {
	encoded := base64.StdEncoding.EncodeToString([]byte("source"))
	return models.JudgeRequest{
		Language:    language,
		SourceCode:  encoded,
		TimeLimit:   2,
		MemoryLimit: 256,
		TestCases: []models.TestCase{{
			Input:          "",
			ExpectedOutput: "",
		}},
	}
}

func TestHandleJudgeAcceptsEveryRegisteredLanguage(t *testing.T) {
	for _, language := range []string{"go", "cpp", "python"} {
		t.Run(language, func(t *testing.T) {
			m := &mockJudger{resp: models.JudgeResult{Status: models.StatusAccepted}}
			h := NewJudgeHandler(m)
			body, _ := json.Marshal(validJudgeRequest(language))
			w := httptest.NewRecorder()

			h.HandleJudge(w, httptest.NewRequest(http.MethodPost, "/judge", bytes.NewReader(body)))

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
			}
			if m.calls != 1 {
				t.Fatalf("judger calls = %d, want 1", m.calls)
			}
			if !m.hadDeadline {
				t.Fatal("expected bounded judge context")
			}
		})
	}
}

func TestHandleJudgeValidatesBeforeTakingExecutionCapacity(t *testing.T) {
	limiter := NewExecutionLimiter(1)
	if !limiter.Acquire() {
		t.Fatal("failed to occupy limiter")
	}
	defer limiter.Release()

	m := &mockJudger{}
	h := NewJudgeHandler(m, limiter)

	invalid := validJudgeRequest("go")
	invalid.CheckerType = "unknown"
	body, _ := json.Marshal(invalid)
	w := httptest.NewRecorder()
	h.HandleJudge(w, httptest.NewRequest(http.MethodPost, "/judge", bytes.NewReader(body)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid request status = %d, want 400 before capacity check", w.Code)
	}

	body, _ = json.Marshal(validJudgeRequest("go"))
	w = httptest.NewRecorder()
	h.HandleJudge(w, httptest.NewRequest(http.MethodPost, "/judge", bytes.NewReader(body)))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("valid request status = %d, want 503 when capacity is occupied", w.Code)
	}
	if m.calls != 0 {
		t.Fatalf("judger calls = %d, want 0", m.calls)
	}
}

func TestHandleJudgeRejectsUnknownLanguageBeforeJudging(t *testing.T) {
	m := &mockJudger{}
	h := NewJudgeHandler(m)
	body, _ := json.Marshal(validJudgeRequest("java"))
	w := httptest.NewRecorder()

	h.HandleJudge(w, httptest.NewRequest(http.MethodPost, "/judge", bytes.NewReader(body)))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if m.calls != 0 {
		t.Fatalf("judger calls = %d, want 0", m.calls)
	}
}
