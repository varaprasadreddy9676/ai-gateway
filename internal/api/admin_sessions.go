package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

func (s *Server) adminSessions(w http.ResponseWriter, r *http.Request) {
	limit, offset := 100, 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000 {
			fail(w, r, 400, "invalid_filter", "limit must be between 1 and 1000", nil)
			return
		}
		limit = n
	}
	if raw := r.URL.Query().Get("offset"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			fail(w, r, 400, "invalid_filter", "offset must be zero or more", nil)
			return
		}
		offset = n
	}
	sessions, err := s.Store.AdminSessions(r.Context(), r.URL.Query().Get("application"), limit, offset)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"data": sessions, "limit": limit, "offset": offset})
}

func (s *Server) adminDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ok, err := s.Store.RequestSessionDeletion(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, 404, "not_found", "session not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if !ok {
		// Either it was already queued, or it is busy with a running turn.
		var state string
		if err := s.Store.DB.QueryRow(r.Context(), `SELECT delete_requested::text FROM sessions WHERE id=$1`, id).Scan(&state); err != nil {
			fail(w, r, 404, "not_found", "session not found", nil)
			return
		}
		if state == "true" {
			writeJSON(w, 202, map[string]string{"status": "deleting"})
			return
		}
		fail(w, r, 409, "session_busy", "the session has an active turn", nil)
		return
	}
	writeJSON(w, 202, map[string]string{"status": "deleting"})
}
