package api

import (
	"context"
	"encoding/json"
	"net/http"

	"rce/internal/models"
)

type Executor interface {
	Execute(ctx context.Context, req models.SubmissionRequest) models.SubmissionResponse
}

type SubmissionHandler struct {
	executor Executor
	limiter  *ExecutionLimiter
}

func NewSubmissionHandler(executor Executor, limiter ...*ExecutionLimiter) *SubmissionHandler {
	h := &SubmissionHandler{executor: executor}
	if len(limiter) > 0 {
		h.limiter = limiter[0]
	}
	return h
}

func (h *SubmissionHandler) HandleSubmit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(map[string]string{"error": "Method not allowed"})
		return
	}

	var req models.SubmissionRequest
	if err := decodeJSON(w, r, maxSubmissionBodyBytes, &req); err != nil {
		writeJSON(w, requestErrorStatus(err), map[string]string{"error": "Invalid request format"})
		return
	}
	if msg, ok := validateSubmission(req); !ok {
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

	ctx, cancel := context.WithTimeout(r.Context(), submissionRequestTimeout)
	defer cancel()
	result := h.executor.Execute(ctx, req)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(result)
}
