package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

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
	turns, version, err := s.sessionTurns(r.Context(), appID(r), v.ID)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, struct {
		sessions.Session
		ContextVersion int64         `json:"context_version"`
		Turns          []sessionTurn `json:"turns"`
	}{v, version, turns})
}

type sessionTurn struct {
	TaskID       string    `json:"task_id"`
	Sequence     int64     `json:"sequence"`
	Status       string    `json:"status"`
	Instructions string    `json:"instructions"`
	Text         string    `json:"text,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// sessionTurns returns the latest 100 turns in order, and the number of turns ever accepted.
func (s *Server) sessionTurns(ctx context.Context, app, id string) ([]sessionTurn, int64, error) {
	var version int64
	if err := s.Store.DB.QueryRow(ctx, `SELECT turn_seq FROM sessions WHERE id=$1 AND application_id=$2`, id, app).Scan(&version); err != nil {
		return nil, 0, err
	}
	rows, err := s.Store.DB.Query(ctx, `SELECT * FROM (SELECT id,COALESCE(session_seq,0) AS seq,status,COALESCE(input->>'instructions',''),COALESCE(result->>'text',''),created_at
		FROM tasks WHERE session_id=$1 AND application_id=$2 ORDER BY session_seq DESC NULLS LAST,created_at DESC LIMIT 100) latest ORDER BY seq,created_at`, id, app)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	turns := []sessionTurn{}
	for rows.Next() {
		var t sessionTurn
		if err = rows.Scan(&t.TaskID, &t.Sequence, &t.Status, &t.Instructions, &t.Text, &t.CreatedAt); err != nil {
			return nil, 0, err
		}
		turns = append(turns, t)
	}
	return turns, version, rows.Err()
}

// sessionMessage appends a turn through the same path as POST /v1/tasks.
func (s *Server) sessionMessage(w http.ResponseWriter, r *http.Request) {
	if s.Sessions == nil {
		fail(w, r, 503, "session_unavailable", "session storage is unavailable", nil)
		return
	}
	var in map[string]json.RawMessage
	if !decode(w, r, &in) {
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
	if in == nil {
		in = map[string]json.RawMessage{}
	}
	if _, set := in["session_id"]; set {
		fail(w, r, 400, "invalid_task", "session_id comes from the URL", nil)
		return
	}
	if _, set := in["profile"]; set {
		fail(w, r, 400, "invalid_task", "a session turn uses the session's profile", nil)
		return
	}
	in["session_id"], in["profile"] = mustJSON(v.ID), mustJSON(v.Profile)
	body := mustJSON(in)
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	s.submitTask(w, r)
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
