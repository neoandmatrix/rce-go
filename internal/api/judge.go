package api

import (
	"context"
	"encoding/json"
	"net/http"

	"rce/internal/judge/languages"
	"rce/internal/models"
)

// Judger evaluates a judge request against a set of test cases. Implemented by
// *judge.Engine; an interface here keeps the handler unit-testable.
type Judger interface {
	Judge(ctx context.Context, req models.JudgeRequest) models.JudgeResult
}

// JudgeHandler serves the /judge endpoint.
type JudgeHandler struct {
	judger Judger
}

func NewJudgeHandler(j Judger) *JudgeHandler {
	return &JudgeHandler{judger: j}
}

// HandleJudge validates a judge request and returns the aggregated verdict.
func (h *JudgeHandler) HandleJudge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}

	var req models.JudgeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request format"})
		return
	}

	if msg, ok := validateJudge(req); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}

	result := h.judger.Judge(r.Context(), req)
	writeJSON(w, http.StatusOK, result)
}

// validateJudge performs cheap request validation before any expensive work.
func validateJudge(req models.JudgeRequest) (string, bool) {
	if _, ok := languages.Lookup(req.Language); !ok {
		return "unsupported language: " + req.Language, false
	}
	if req.SourceCode == "" {
		return "source_code is required", false
	}
	if len(req.TestCases) == 0 {
		return "at least one test case is required", false
	}
	if req.TimeLimit <= 0 {
		return "time_limit must be > 0", false
	}
	if req.MemoryLimit <= 0 {
		return "memory_limit must be > 0", false
	}
	return "", true
}
