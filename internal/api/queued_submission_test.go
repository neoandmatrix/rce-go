package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"rce/internal/db"
	"rce/internal/models"
)

type fakeSubmissionStore struct {
	created   []models.SubmissionRecord
	createErr error
	records   map[uuid.UUID]models.SubmissionRecord
}

func (f *fakeSubmissionStore) CreateSubmission(_ context.Context, s models.SubmissionRecord) error {
	if f.createErr != nil {
		return f.createErr
	}
	f.created = append(f.created, s)
	return nil
}

func (f *fakeSubmissionStore) GetSubmission(_ context.Context, id uuid.UUID) (models.SubmissionRecord, error) {
	r, ok := f.records[id]
	if !ok {
		return models.SubmissionRecord{}, fmt.Errorf("get submission: %w", db.ErrNotFound)
	}
	return r, nil
}

type recordingEnqueuer struct {
	ids []uuid.UUID
	err error
}

func (r *recordingEnqueuer) EnqueueJudge(_ context.Context, id uuid.UUID) error {
	r.ids = append(r.ids, id)
	return r.err
}

func newQueuedMux(store *fakeSubmissionStore, enq *recordingEnqueuer) *http.ServeMux {
	h := NewQueuedSubmissionHandler(store, enq, slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	mux.HandleFunc("POST /submissions", h.HandleCreate)
	mux.HandleFunc("GET /submissions/{id}", h.HandleGet)
	return mux
}

func createBody(t *testing.T, mutate func(*models.CreateSubmissionRequest)) *bytes.Buffer {
	t.Helper()
	req := models.CreateSubmissionRequest{
		UserID:     uuid.New(),
		ProblemID:  uuid.New(),
		Language:   "python",
		SourceCode: base64.StdEncoding.EncodeToString([]byte("print(1)")),
	}
	if mutate != nil {
		mutate(&req)
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewBuffer(b)
}

func TestCreateSubmission_StoresQueuedAndEnqueues(t *testing.T) {
	store := &fakeSubmissionStore{}
	enq := &recordingEnqueuer{}
	w := httptest.NewRecorder()
	newQueuedMux(store, enq).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/submissions", createBody(t, nil)))

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	if len(store.created) != 1 || len(enq.ids) != 1 || store.created[0].ID != enq.ids[0] {
		t.Fatalf("created=%v enqueued=%v; want the stored id enqueued", store.created, enq.ids)
	}
	rec := store.created[0]
	if rec.State != models.SubmissionQueued || string(rec.SourceCode) != "print(1)" {
		t.Fatalf("record = %+v; want queued with decoded source", rec)
	}
	if loc := w.Header().Get("Location"); loc != "/submissions/"+rec.ID.String() {
		t.Fatalf("Location = %q", loc)
	}
}

func TestCreateSubmission_EnqueueFailureStillAccepts(t *testing.T) {
	store := &fakeSubmissionStore{}
	w := httptest.NewRecorder()
	newQueuedMux(store, &recordingEnqueuer{err: errors.New("redis down")}).
		ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/submissions", createBody(t, nil)))
	if w.Code != http.StatusAccepted || len(store.created) != 1 {
		t.Fatalf("status = %d; the stored row is recovered by the sweeper, so the request succeeds", w.Code)
	}
}

func TestCreateSubmission_Rejections(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*models.CreateSubmissionRequest)
		store  *fakeSubmissionStore
		want   int
	}{
		{"unsupported language", func(r *models.CreateSubmissionRequest) { r.Language = "cobol" }, nil, http.StatusBadRequest},
		{"missing problem", func(r *models.CreateSubmissionRequest) { r.ProblemID = uuid.Nil }, nil, http.StatusBadRequest},
		{"empty source", func(r *models.CreateSubmissionRequest) { r.SourceCode = "" }, nil, http.StatusBadRequest},
		{"bad base64", func(r *models.CreateSubmissionRequest) { r.SourceCode = "!!!" }, nil, http.StatusBadRequest},
		{"unknown problem", nil, &fakeSubmissionStore{createErr: fmt.Errorf("insert: %w", db.ErrInvalidReference)}, http.StatusUnprocessableEntity},
		{"database down", nil, &fakeSubmissionStore{createErr: errors.New("conn refused")}, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.store
			if store == nil {
				store = &fakeSubmissionStore{}
			}
			enq := &recordingEnqueuer{}
			w := httptest.NewRecorder()
			newQueuedMux(store, enq).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/submissions", createBody(t, tc.mutate)))
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body)
			}
			if len(enq.ids) != 0 {
				t.Fatal("rejected submission must not be enqueued")
			}
		})
	}
}

func TestGetSubmission(t *testing.T) {
	verdict := models.StatusAccepted
	rec := models.SubmissionRecord{ID: uuid.New(), Language: "go", SourceCode: []byte("secret"), State: models.SubmissionFinished, Verdict: &verdict}
	mux := newQueuedMux(&fakeSubmissionStore{records: map[uuid.UUID]models.SubmissionRecord{rec.ID: rec}}, &recordingEnqueuer{})

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/submissions/"+rec.ID.String(), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["verdict"] != "AC" || body["state"] != "finished" {
		t.Fatalf("body = %v", body)
	}
	if _, leaked := body["source_code"]; leaked {
		t.Fatal("source code must not be returned")
	}

	for path, want := range map[string]int{
		"/submissions/" + uuid.NewString(): http.StatusNotFound,
		"/submissions/not-a-uuid":          http.StatusBadRequest,
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Fatalf("GET %s = %d, want %d", path, w.Code, want)
		}
	}
}
