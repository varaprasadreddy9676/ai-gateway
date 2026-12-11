package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/riverqueue/river"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"github.com/varaprasadreddy9676/ai-gateway/internal/webhooks"
)

func (s *Server) listWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	appID, ok := appIDParamAllowed(w, r)
	if !ok {
		return
	}
	exists, err := s.Store.ApplicationExists(r.Context(), appID)
	if err != nil {
		internalError(w, r)
		return
	}
	if !exists {
		fail(w, r, http.StatusNotFound, "not_found", "application not found", nil)
		return
	}
	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			fail(w, r, http.StatusBadRequest, "invalid_filter", "limit must be between 1 and 200", nil)
			return
		}
		limit = n
	}
	var cursor int64
	if raw := strings.TrimSpace(q.Get("cursor")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			fail(w, r, http.StatusBadRequest, "invalid_filter", "cursor must be a positive integer", nil)
			return
		}
		cursor = n
	}
	statusFilter := strings.TrimSpace(q.Get("status"))
	if statusFilter != "" && statusFilter != webhooks.StatusPending && statusFilter != webhooks.StatusDelivering &&
		statusFilter != webhooks.StatusRetry && statusFilter != webhooks.StatusDelivered && statusFilter != webhooks.StatusDead {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "invalid delivery status filter", nil)
		return
	}
	res, err := webhooks.ListDeliveries(r.Context(), s.Store.DB, webhooks.DeliveryFilter{
		ApplicationID: appID,
		Status:        statusFilter,
		Event:         strings.TrimSpace(q.Get("event")),
		Limit:         limit,
		Cursor:        cursor,
	})
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) getWebhookDelivery(w http.ResponseWriter, r *http.Request) {
	appID, ok := appIDParamAllowed(w, r)
	if !ok {
		return
	}
	deliveryID, err := strconv.ParseInt(chi.URLParam(r, "deliveryID"), 10, 64)
	if err != nil || deliveryID < 1 {
		fail(w, r, http.StatusBadRequest, "invalid_request", "deliveryID must be a positive integer", nil)
		return
	}
	d, err := webhooks.GetDelivery(r.Context(), s.Store.DB, appID, deliveryID)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, r, http.StatusNotFound, "not_found", "webhook delivery not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) retryWebhookDelivery(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "id")
	deliveryID, err := strconv.ParseInt(chi.URLParam(r, "deliveryID"), 10, 64)
	if err != nil || deliveryID < 1 {
		fail(w, r, http.StatusBadRequest, "invalid_request", "deliveryID must be a positive integer", nil)
		return
	}

	var updated webhooks.Delivery
	var notFound bool
	err = s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		tag, err := s.Store.Conn(txCtx).Exec(txCtx, `
			UPDATE webhook_deliveries
			SET status='pending', next_attempt_at=now(), last_error='', last_status_code=NULL
			WHERE application_id=$1 AND id=$2 AND status IN ('dead','retry')`, appID, deliveryID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var exists bool
			if e := s.Store.Conn(txCtx).QueryRow(txCtx, `SELECT EXISTS(SELECT 1 FROM webhook_deliveries WHERE application_id=$1 AND id=$2)`, appID, deliveryID).Scan(&exists); e == nil && !exists {
				notFound = true
				return nil
			}
			return errors.New("delivery_not_retryable")
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "webhook_delivery.retry",
			ResourceType: "webhook_delivery",
			ResourceID:   strconv.FormatInt(deliveryID, 10),
			AppID:        appID,
			Summary:      "Queued retry for webhook delivery #" + strconv.FormatInt(deliveryID, 10),
		})
	})
	if isAuditFail(err) {
		fail(w, r, http.StatusInternalServerError, "audit_failed", "audit log write failed", nil)
		return
	}
	if notFound {
		fail(w, r, http.StatusNotFound, "not_found", "webhook delivery not found", nil)
		return
	}
	if err != nil && err.Error() == "delivery_not_retryable" {
		fail(w, r, http.StatusConflict, "invalid_state", "only dead or retry deliveries can be manually retried", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if s.River != nil {
		_, _ = s.River.Insert(r.Context(), webhooks.DeliveryArgs{DeliveryID: deliveryID}, &river.InsertOpts{
			Queue:       webhooks.Queue,
			MaxAttempts: webhooks.RetryMax(),
		})
	}
	updated, err = webhooks.GetDelivery(r.Context(), s.Store.DB, appID, deliveryID)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}

func (s *Server) rotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "id")
	key, err := secrets.LoadKey()
	if err != nil {
		fail(w, r, http.StatusServiceUnavailable, "webhook_unavailable", "the master key is not configured", nil)
		return
	}
	var res webhooks.RotationResult
	var notConfigured, notFound bool
	err = s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		rotated, err := webhooks.RotateSecret(txCtx, s.Store, key, appID, webhooks.SecretOverlap())
		if errors.Is(err, store.ErrNotFound) {
			notFound = true
			return nil
		}
		if err != nil {
			if strings.Contains(err.Error(), "no webhook configured") {
				notConfigured = true
				return nil
			}
			return err
		}
		res = rotated
		snap, _ := json.Marshal(map[string]any{
			"key_id":             rotated.KeyID,
			"prev_key_id":        rotated.PrevKeyID,
			"overlap_expires_at": rotated.OverlapExpiresAt,
		})
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "application.webhook.rotate_secret",
			ResourceType: "webhook",
			ResourceID:   appID,
			AppID:        appID,
			Summary:      "Rotated webhook signing secret to key " + rotated.KeyID,
			After:        snap,
		})
	})
	if isAuditFail(err) {
		fail(w, r, http.StatusInternalServerError, "audit_failed", "audit log write failed", nil)
		return
	}
	if notFound {
		fail(w, r, http.StatusNotFound, "not_found", "application not found", nil)
		return
	}
	if notConfigured {
		fail(w, r, http.StatusBadRequest, "invalid_webhook", "configure a webhook endpoint before rotating its secret", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) webhookHealth(w http.ResponseWriter, r *http.Request) {
	appID, ok := appIDParamAllowed(w, r)
	if !ok {
		return
	}
	h, err := webhooks.AppWebhookHealth(r.Context(), s.Store.DB, appID)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, r, http.StatusNotFound, "not_found", "application not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, h)
}
