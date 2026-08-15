package handlers

import (
	"encoding/json"
	"net/http"
)

// HealthHandler is a lightweight liveness/readiness probe. It reports that the
// process is up and able to serve requests. Deeper dependency checks (Docker,
// Redis, Postgres) are added in later phases as those dependencies are wired in.
func HealthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}
