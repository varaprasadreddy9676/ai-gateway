package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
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
	var notFound bool
	var prevURL string
	err = s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		prev, existingSec, _ := s.Store.ApplicationWebhook(txCtx, appID)
		prevURL = prev
		ok, err := s.Store.SetApplicationWebhook(txCtx, appID, in.URL, secretEnc)
		if err != nil {
			return err
		}
		if !ok {
			notFound = true
			return nil
		}
		var beforeSnap json.RawMessage
		if prevURL != "" {
			beforeSnap = audit.WebhookSnapshot(appID, prevURL, len(existingSec) > 0)
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "application.webhook.set",
			ResourceType: "webhook",
			ResourceID:   appID,
			AppID:        appID,
			Summary:      "Updated webhook URL for application " + appID,
			Before:       beforeSnap,
			After:        audit.WebhookSnapshot(appID, in.URL, true),
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if notFound {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": in.URL, "secret_set": true})
}

func (s *Server) deleteApplicationWebhook(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "id")
	var notFound bool
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		prevURL, existingSec, _ := s.Store.ApplicationWebhook(txCtx, appID)
		ok, err := s.Store.ClearApplicationWebhook(txCtx, appID)
		if err != nil {
			return err
		}
		if !ok {
			notFound = true
			return nil
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "application.webhook.delete",
			ResourceType: "webhook",
			ResourceID:   appID,
			AppID:        appID,
			Summary:      "Removed webhook for application " + appID,
			Before:       audit.WebhookSnapshot(appID, prevURL, len(existingSec) > 0),
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if notFound {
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
	if _, err := s.River.Insert(ctx, webhooks.Args{TaskID: taskID}, &river.InsertOpts{Queue: webhooks.Queue, MaxAttempts: webhooks.RetryMax()}); err != nil {
		slog.Warn("webhook enqueue", "task", taskID, "error", err)
	}
}

// enqueueWebhookEvent delivers a non-task event, such as budget.alert, to the application's
// callback. It is a no-op when the application has no callback or this process has no queue.
func (s *Server) enqueueWebhookEvent(ctx context.Context, appID, event string, payload any) {
	if s.River == nil || s.Store == nil || s.Store.DB == nil {
		return
	}
	var target string
	if err := s.Store.DB.QueryRow(ctx, `SELECT COALESCE(webhook_url,'') FROM applications WHERE id=$1`, appID).Scan(&target); err != nil || target == "" {
		return
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	if _, err := s.River.Insert(ctx, webhooks.EventArgs{ApplicationID: appID, Event: event, Payload: body}, &river.InsertOpts{Queue: webhooks.Queue, MaxAttempts: webhooks.RetryMax()}); err != nil {
		slog.Warn("webhook event enqueue", "application", appID, "event", event, "error", err)
	}
}

// maybeBudgetAlert sends one budget.alert per month once recorded spend reaches the
// application's alert threshold. Spend is the recorded cost_usd of this month's requests.
func (s *Server) maybeBudgetAlert(ctx context.Context, appID string) {
	if s.Store == nil || s.Store.DB == nil {
		return
	}
	var budget float64
	var pct int
	if err := s.Store.DB.QueryRow(ctx, `SELECT budget_usd, budget_alert_pct FROM applications WHERE id=$1`, appID).Scan(&budget, &pct); err != nil || budget <= 0 || pct <= 0 {
		return
	}
	spend, err := s.Store.ApplicationMonthSpendDetailed(ctx, appID)
	if err != nil || spend.SpentUSD < budget*float64(pct)/100 {
		return
	}
	now := time.Now().UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	claimed, err := s.Store.ClaimBudgetAlert(ctx, appID, month)
	if err != nil || !claimed {
		return
	}
	s.enqueueWebhookEvent(ctx, appID, "budget.alert", map[string]any{
		"event":                     "budget.alert",
		"application_id":            appID,
		"budget_usd":                budget,
		"spent_usd":                 spend.SpentUSD,
		"budget_spend_micros":       spend.SpentMicros,
		"budget_basis":              spend.Basis,
		"budget_included_estimated": spend.IncludedEstimated,
		"alert_pct":                 pct,
		"period":                    now.Format("2006-01"),
	})
}
