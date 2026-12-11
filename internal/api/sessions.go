package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/profiles"
	"github.com/varaprasadreddy9676/ai-gateway/internal/sessions"
)

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Profile        string `json:"profile"`
		Workspace      string `json:"workspace"`
		WorkspaceWrite bool   `json:"workspace_write"`
		WorkspaceCopy  bool   `json:"workspace_copy"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Profile == "" {
		fail(w, r, 400, "invalid_session", "profile is required", nil)
		return
	}
	if s.Sessions == nil {
		fail(w, r, 503, "session_unavailable", "session storage is unavailable", nil)
		return
	}
	if status, typ, message := s.validateWorkspaceRequest(r, appID(r), workspaceRequest{
		Workspace: in.Workspace,
		Write:     in.WorkspaceWrite,
		Copy:      in.WorkspaceCopy,
	}, "invalid_session"); status != 0 {
		fail(w, r, status, typ, message, nil)
		return
	}
	sessionReqs := []string{"sessions"}
	if in.WorkspaceWrite {
		sessionReqs = append(sessionReqs, "workspaceWrite")
	}
	if comp, compErr := profiles.CheckCompatibility(r.Context(), s.Store, in.Profile, sessionReqs); compErr == nil && comp.ProfileExists && comp.TotalTargets > 0 && comp.CompatibleTargets == 0 {
		fail(w, r, http.StatusUnprocessableEntity, "incompatible_profile", "profile has no target supporting sessions and requested options", map[string]any{
			"required":          comp.Required,
			"missing_by_target": comp.MissingByTarget,
		})
		return
	}
	v, err := s.Sessions.Create(r.Context(), appID(r), in.Profile, randomID(), sessions.Options{
		Workspace:         in.Workspace,
		WorkspaceWritable: in.WorkspaceWrite,
		WorkspaceCopy:     in.WorkspaceCopy,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 400, "invalid_profile", "unknown profile", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": v.ID})
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	if s.Sessions == nil {
		fail(w, r, 503, "session_unavailable", "session storage is unavailable", nil)
		return
	}
	v, err := s.Sessions.Get(r.Context(), appID(r), chi.URLParam(r, "id"))
	if errors.Is(err, sessions.ErrNotFound) {
		fail(w, r, 404, "not_found", "session not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	if s.Sessions == nil {
		fail(w, r, 503, "session_unavailable", "session storage is unavailable", nil)
		return
	}
	err := s.Sessions.Delete(r.Context(), appID(r), chi.URLParam(r, "id"))
	if errors.Is(err, sessions.ErrDeleteQueued) {
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "deleting"})
		return
	}
	if errors.Is(err, sessions.ErrNotFound) {
		fail(w, r, 404, "not_found", "session not found or busy", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
