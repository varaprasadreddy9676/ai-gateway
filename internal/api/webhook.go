package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
	"github.com/varaprasadreddy9676/ai-gateway/internal/webhooks"
)

// setApplicationWebhook stores a callback URL and its signing secret. The secret is write-only:
// the response only says that one is set.
func (s *Server) setApplicationWebhook(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL    string `json:"url"`
		Secret string `json:"secret"`
	}
	if !decode(w, r, &in) {
		return
	}
	appID := chi.URLParam(r, "id")
	if err := webhooks.ValidateURL(in.URL); err != nil {
		fail(w, r, 400, "invalid_webhook", err.Error(), nil)
		return
	}
	key, err := secrets.LoadKey()
	if err != nil {
		fail(w, r, 503, "webhook_unavailable", "the master key is not configured", nil)
		return
	}
	var secretEnc []byte
	if strings.TrimSpace(in.Secret) == "" {
		_, existing, err := s.Store.ApplicationWebhook(r.Context(), appID)
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, r, 404, "not_found", "application not found", nil)
			return
		}
		if err != nil {
			internalError(w, r)
			return
		}
		if len(existing) == 0 {
			fail(w, r, 400, "invalid_webhook", "secret is required the first time a webhook is set", nil)
			return
		}
		secretEnc = existing
	} else {
		if len(in.Secret) < 16 {
			fail(w, r, 400, "invalid_webhook", "secret must be at least 16 characters", nil)
			return
		}
		if secretEnc, err = secrets.Encrypt(key, appID, []byte(in.Secret)); err != nil {
			internalError(w, r)
			return
		}
	}
	ok, err := s.Store.SetApplicationWebhook(r.Context(), appID, in.URL, secretEnc)
	if err != nil {
		internalError(w, r)
		return
	}
	if !ok {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": in.URL, "secret_set": true})
}

func (s *Server) deleteApplicationWebhook(w http.ResponseWriter, r *http.Request) {
	ok, err := s.Store.ClearApplicationWebhook(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		internalError(w, r)
		return
	}
	if !ok {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// enqueueWebhook asks for a terminal task event to be delivered. It is a no-op when the
// application has no callback or this process has no queue client.
func (s *Server) enqueueWebhook(ctx context.Context, taskID string) {
	if s.River == nil || s.Store == nil || s.Store.DB == nil {
		return
	}
	var target string
	if err := s.Store.DB.QueryRow(ctx, `SELECT COALESCE(a.webhook_url,'') FROM tasks t JOIN applications a ON a.id=t.application_id WHERE t.id=$1`, taskID).Scan(&target); err != nil || target == "" {
		return
	}
	if _, err := s.River.Insert(ctx, webhooks.Args{TaskID: taskID}, &river.InsertOpts{Queue: webhooks.Queue, MaxAttempts: 5}); err != nil {
		slog.Warn("webhook enqueue", "task", taskID, "error", err)
	}
}
