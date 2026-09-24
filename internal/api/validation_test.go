package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rce/internal/models"
)

func validSubmissionRequest() models.SubmissionRequest {
	return models.SubmissionRequest{
		Language:    "go",
		SourceCode:  base64.StdEncoding.EncodeToString([]byte("package main")),
		Stdin:       "",
		MemoryLimit: 64,
		TimeLimit:   1,
	}
}

func TestValidateSubmissionRejectsUnsafeLimitsAndPayloads(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*models.SubmissionRequest)
	}{
		{"unknown language", func(r *models.SubmissionRequest) { r.Language = "java" }},
		{"invalid source base64", func(r *models.SubmissionRequest) { r.SourceCode = "!!!" }},
		{"source too large", func(r *models.SubmissionRequest) {
			r.SourceCode = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), maxSourceBytes+1))
		}},
		{"stdin too large", func(r *models.SubmissionRequest) {
			r.Stdin = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), maxStdinBytes+1))
		}},
		{"zero time", func(r *models.SubmissionRequest) { r.TimeLimit = 0 }},
		{"excessive time", func(r *models.SubmissionRequest) { r.TimeLimit = maxTimeLimitSec + 1 }},
		{"low memory", func(r *models.SubmissionRequest) { r.MemoryLimit = minMemoryMB - 1 }},
		{"excessive memory", func(r *models.SubmissionRequest) { r.MemoryLimit = maxMemoryMB + 1 }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := validSubmissionRequest()
			tc.mutate(&req)
			if msg, ok := validateSubmission(req); ok {
				t.Fatalf("validateSubmission unexpectedly accepted request; message=%q", msg)
			}
		})
	}
}

func TestValidateJudgeRejectsUnsafeShape(t *testing.T) {
	req := validJudgeRequest("go")
	req.CheckerType = "custom-shell"
	if _, ok := validateJudge(req); ok {
		t.Fatal("expected unknown checker rejection")
	}

	req = validJudgeRequest("go")
	req.OutputLimit = maxOutputKB + 1
	if _, ok := validateJudge(req); ok {
		t.Fatal("expected excessive output limit rejection")
	}

	req = validJudgeRequest("go")
	req.TestCases = make([]models.TestCase, maxTestCases+1)
	if _, ok := validateJudge(req); ok {
		t.Fatal("expected excessive test count rejection")
	}

	req = validJudgeRequest("go")
	req.TimeLimit = maxTimeLimitSec
	req.TestCases = make([]models.TestCase, maxJudgeExecutionSec/maxTimeLimitSec+1)
	if _, ok := validateJudge(req); ok {
		t.Fatal("expected excessive aggregate execution budget rejection")
	}
}

func TestHandleSubmitRejectsOversizedBody(t *testing.T) {
	h := NewSubmissionHandler(&mockExecutor{})
	req := validSubmissionRequest()
	req.SourceCode = strings.Repeat("A", maxSubmissionBodyBytes)
	body, _ := json.Marshal(req)
	w := httptest.NewRecorder()

	h.HandleSubmit(w, httptest.NewRequest(http.MethodPost, "/submit", bytes.NewReader(body)))

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413; body=%s", w.Code, w.Body.String())
	}
}

func TestHandleSubmitRejectsUnknownJSONField(t *testing.T) {
	h := NewSubmissionHandler(&mockExecutor{})
	body := `{"language":"go","source_code":"cGFja2FnZSBtYWlu","stdin":"","memory_limit":64,"time_limit":1,"admin":true}`
	w := httptest.NewRecorder()

	h.HandleSubmit(w, httptest.NewRequest(http.MethodPost, "/submit", strings.NewReader(body)))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}
