package api

import (
	"context"
	"net/http"

	"rce/internal/models"
)

// Judger evaluates a judge request against a set of test cases. Implemented by
// *judge.Engine; an interface here keeps the handler unit-testable.
type Judger interface {
	Judge(ctx context.Context, req models.JudgeRequest) models.JudgeResult
}

// JudgeHandler serves the /judge endpoint.
type JudgeHandler struct {
	judger  Judger
	limiter *ExecutionLimiter
}

func NewJudgeHandler(j Judger, limiter ...*ExecutionLimiter) *JudgeHandler {
	h := &JudgeHandler{judger: j}
	if len(limiter) > 0 {
		h.limiter = limiter[0]
	}
	return h
}

// HandleJudge validates a judge request and returns the aggregated verdict.
func (h *JudgeHandler) HandleJudge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}

	var req models.JudgeRequest
	if err := decodeJSON(w, r, maxJudgeBodyBytes, &req); err != nil {
		writeJSON(w, requestErrorStatus(err), map[string]string{"error": "Invalid request format"})
		return
	}

	if msg, ok := validateJudge(req); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}

	if h.limiter != nil && !h.limiter.Acquire() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "judge capacity exhausted; retry later"})
		return
	}
	if h.limiter != nil {
		defer h.limiter.Release()
	}

	ctx, cancel := context.WithTimeout(r.Context(), judgeRequestTimeout)
	defer cancel()
	result := h.judger.Judge(ctx, req)
	writeJSON(w, http.StatusOK, result)
}
