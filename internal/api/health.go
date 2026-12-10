package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	// readyCheckTimeout keeps readiness inside a typical 1-5s probe budget.
	readyCheckTimeout = 2 * time.Second
	// workerStaleAfter is four times the worker heartbeat interval (15s).
	workerStaleAfter = 60 * time.Second
)

// health is a liveness probe: the process is up. It deliberately touches no dependencies,
// so a database blip does not get the container restarted.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ready reports whether this process can serve requests. The database must answer. A worker
// heartbeat is reported always, but only fails readiness when GW_READY_REQUIRE_WORKER is set:
// a gateway with only model-engine accounts is fully usable without a worker.
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readyCheckTimeout)
	defer cancel()
	checks := map[string]string{"database": "error", "worker": "missing"}
	ready := true
	if s.Store == nil || s.Store.DB == nil || s.Store.DB.Ping(ctx) != nil {
		ready = false
	} else {
		checks["database"] = "ok"
		var lastSeen *time.Time
		if err := s.Store.DB.QueryRow(ctx, `SELECT max(last_seen) FROM services_heartbeat WHERE name='worker'`).Scan(&lastSeen); err == nil && lastSeen != nil {
			if time.Since(*lastSeen) <= workerStaleAfter {
				checks["worker"] = "ok"
			} else {
				checks["worker"] = "stale"
			}
		}
	}
	if checks["worker"] != "ok" && requireWorker() {
		ready = false
	}
	status, state := http.StatusOK, "ok"
	if !ready {
		status, state = http.StatusServiceUnavailable, "unavailable"
	}
	writeJSON(w, status, map[string]any{"status": state, "checks": checks})
}

func requireWorker() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GW_READY_REQUIRE_WORKER"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
