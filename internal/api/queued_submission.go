package api

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"rce/internal/db"
	"rce/internal/judge/languages"
	"rce/internal/models"
	"rce/internal/queue"
)

const maxCreateSubmissionBodyBytes = 2 << 20

// SubmissionStore is the subset of db.Repository the async endpoints use.
type SubmissionStore interface {
	CreateSubmission(ctx context.Context, s models.SubmissionRecord) error
	GetSubmission(ctx context.Context, id uuid.UUID) (models.SubmissionRecord, error)
}

// QueuedSubmissionHandler serves the asynchronous judging API. It never runs
// user code: it records the submission and hands it to the worker pool.
type QueuedSubmissionHandler struct {
	store    SubmissionStore
	enqueuer queue.Enqueuer
	log      *slog.Logger
	now      func() time.Time
}

func NewQueuedSubmissionHandler(store SubmissionStore, enqueuer queue.Enqueuer, log *slog.Logger) *QueuedSubmissionHandler {
	return &QueuedSubmissionHandler{store: store, enqueuer: enqueuer, log: log, now: time.Now}
}

// HandleCreate is POST /submissions. The row is written before the task is
// enqueued; if the enqueue fails the submission is still accepted, because the
// worker Sweeper re-enqueues queued rows whose task went missing.
func (h *QueuedSubmissionHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	var req models.CreateSubmissionRequest
	if err := decodeJSON(w, r, maxCreateSubmissionBodyBytes, &req); err != nil {
		writeJSON(w, requestErrorStatus(err), map[string]string{"error": "Invalid request format"})
		return
	}
	if req.UserID == uuid.Nil || req.ProblemID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "user_id and problem_id are required"})
		return
	}
	if _, ok := languages.Lookup(req.Language); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported language: " + req.Language})
		return
	}
	if err := validateEncoded("source_code", req.SourceCode, maxSourceBytes, false); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	source, _ := base64.StdEncoding.DecodeString(req.SourceCode) // validated above

	record := models.SubmissionRecord{
		ID:         uuid.New(),
		UserID:     req.UserID,
		ProblemID:  req.ProblemID,
		Language:   req.Language,
		SourceCode: source,
		State:      models.SubmissionQueued,
		CreatedAt:  h.now(),
	}
	if err := h.store.CreateSubmission(r.Context(), record); err != nil {
		if errors.Is(err, db.ErrInvalidReference) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "unknown user_id or problem_id"})
			return
		}
		h.log.Error("create submission", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not store submission"})
		return
	}

	if err := h.enqueuer.EnqueueJudge(r.Context(), record.ID); err != nil {
		h.log.Warn("enqueue failed; sweeper will retry", "submission_id", record.ID, "error", err)
	}

	w.Header().Set("Location", "/submissions/"+record.ID.String())
	writeJSON(w, http.StatusAccepted, map[string]any{"id": record.ID, "state": record.State})
}

// HandleGet is GET /submissions/{id}. Clients poll it until state is finished
// or failed (pushed over WebSockets in Phase 06).
func (h *QueuedSubmissionHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid submission id"})
		return
	}
	record, err := h.store.GetSubmission(r.Context(), id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "submission not found"})
			return
		}
		h.log.Error("get submission", "submission_id", id, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load submission"})
		return
	}
	writeJSON(w, http.StatusOK, models.NewSubmissionView(record))
}
