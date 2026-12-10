package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

func (s *Server) modelsUnion(w http.ResponseWriter, r *http.Request) {
	engine := r.URL.Query().Get("engine")
	if engine == "" {
		fail(w, r, 400, "invalid_filter", "engine is required", nil)
		return
	}
	out, err := s.Store.ModelsUnion(r.Context(), engine)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) accountModels(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var exists bool
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM accounts WHERE id=$1)`, id).Scan(&exists); err != nil {
		internalError(w, r)
		return
	}
	if !exists {
		fail(w, r, 404, "not_found", "account not found", nil)
		return
	}
	models, err := s.Store.AccountModels(r.Context(), id)
	if err != nil {
		internalError(w, r)
		return
	}
	var refreshed any
	var lastError string
	if err = s.Store.DB.QueryRow(r.Context(), `SELECT refreshed_at,last_error FROM account_model_refresh WHERE account_id=$1`, id).Scan(&refreshed, &lastError); err != nil && !errors.Is(err, store.ErrNotFound) {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"models": models, "last_refreshed_at": refreshed, "last_error": lastError})
}

func (s *Server) refreshAccountModels(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if s.Logins == nil {
		fail(w, r, 503, "worker_unavailable", "account worker is unavailable", nil)
		return
	}
	if err := s.Logins.RefreshModels(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fail(w, r, 404, "not_found", "account not found", nil)
		} else {
			fail(w, r, 400, "models_refresh_unavailable", err.Error(), nil)
		}
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
