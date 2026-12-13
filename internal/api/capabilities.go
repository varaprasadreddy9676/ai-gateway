package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
)

type targetCapability struct {
	Engine        string                     `json:"engine"`
	Model         string                     `json:"model"`
	Status        string                     `json:"status"`
	CooldownUntil *time.Time                 `json:"cooldown_until,omitempty"`
	Capabilities  engines.EngineCapabilities `json:"capabilities"`
}

// profileCapabilities reports what the calling application can get from a profile right now.
// Account names and IDs are operator details and are not returned.
func (s *Server) profileCapabilities(w http.ResponseWriter, r *http.Request) {
	profile := chi.URLParam(r, "profile")
	var timeout int
	err := s.Store.DB.QueryRow(r.Context(), `SELECT timeout_s FROM profiles WHERE name=$1`, profile).Scan(&timeout)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "profile not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	options, err := router.Options(r.Context(), s.Store.DB, appID(r), profile)
	if err != nil {
		internalError(w, r)
		return
	}
	// A profile is visible to an application only when its target resolves to at
	// least one account explicitly allowed for that application.
	if len(options) == 0 {
		fail(w, r, 404, "not_found", "profile not found", nil)
		return
	}
	fs, err := s.fileStore()
	if err != nil {
		internalError(w, r)
		return
	}
	targets := []targetCapability{}
	available := false
	for _, o := range options {
		t := targetCapability{Engine: o.Engine, Model: o.Model, Status: "available", Capabilities: o.Capabilities}
		if o.Reason != "" {
			t.Status = o.Reason
		} else {
			available = true
		}
		if o.CooldownUntil != nil && o.CooldownUntil.After(time.Now()) {
			t.CooldownUntil = o.CooldownUntil
		}
		targets = append(targets, t)
	}
	writeJSON(w, 200, map[string]any{
		"profile": profile, "available": available, "timeout_seconds": timeout, "targets": targets,
		"limits": map[string]any{"inline_files_bytes": 1 << 20, "file_bytes": fs.MaxFileBytes(), "task_input_bytes": fs.MaxTaskInputBytes()},
	})
}
