package handlers

import (
	"encoding/json"
	"net/http"

	"rce/types"
)

// TODO check this how appropriate is this.
type Executor interface {
	Execute(req types.SubmissionRequest) types.SubmissionResponse
}

type SubmissionHandler struct {
	executor Executor
}

func NewSubmissionHandler(executor Executor) *SubmissionHandler {
	return &SubmissionHandler{executor: executor}
}

func (h *SubmissionHandler) HandleSubmit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(map[string]string{"error": "Method not allowed"})
		return
	}

	var req types.SubmissionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "Invalid request format"})
		return
	}

	result := h.executor.Execute(req)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(result)
}
