package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
)

type appDataCounts struct {
	Tasks             int64 `json:"tasks"`
	TaskEvents        int64 `json:"task_events"`
	TaskInputs        int64 `json:"task_inputs"`
	Requests          int64 `json:"requests"`
	Files             int64 `json:"files"`
	WebhookDeliveries int64 `json:"webhook_deliveries"`
	Sessions          int64 `json:"sessions"`
}

func (s *Server) appDataSummary(ctx context.Context, appID string) (appDataCounts, error) {
	var c appDataCounts
	err := s.Store.Conn(ctx).QueryRow(ctx, `
		SELECT
		  (SELECT count(*) FROM tasks WHERE application_id=$1),
		  (SELECT count(*) FROM task_events e JOIN tasks t ON t.id=e.task_id WHERE t.application_id=$1),
		  (SELECT count(*) FROM task_inputs i JOIN tasks t ON t.id=i.task_id WHERE t.application_id=$1),
		  (SELECT count(*) FROM requests WHERE application_id=$1),
		  (SELECT count(*) FROM files WHERE application_id=$1),
		  (SELECT count(*) FROM webhook_deliveries WHERE application_id=$1),
		  (SELECT count(*) FROM sessions WHERE application_id=$1)`, appID).
		Scan(&c.Tasks, &c.TaskEvents, &c.TaskInputs, &c.Requests, &c.Files, &c.WebhookDeliveries, &c.Sessions)
	return c, err
}

func (s *Server) getAppData(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "id")
	if !checkAppAccess(w, r, appID) {
		return
	}
	if !isAdminRole(r) {
		fail(w, r, 403, "forbidden", "admin role required to view app data controls", nil)
		return
	}
	var name string
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT name FROM applications WHERE id=$1`, appID).Scan(&name); err != nil {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	counts, err := s.appDataSummary(r.Context(), appID)
	if err != nil {
		internalError(w, r)
		return
	}
	var active int64
	_ = s.Store.DB.QueryRow(r.Context(), `SELECT count(*) FROM tasks WHERE application_id=$1 AND status IN ('queued','running')`, appID).Scan(&active)
	writeJSON(w, http.StatusOK, map[string]any{
		"application_id": appID,
		"name":           name,
		"active_tasks":   active,
		"counts":         counts,
		"scope":          "tasks, task events, task inputs, requests, files, webhook deliveries, and sessions; session volumes are queued for worker cleanup; application settings, keys, and audit history are retained",
	})
}

func (s *Server) deleteAppData(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "id")
	if !checkAppAccess(w, r, appID) {
		return
	}
	if !isAdminRole(r) {
		fail(w, r, 403, "forbidden", "admin role required to delete app data", nil)
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	var name string
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT name FROM applications WHERE id=$1`, appID).Scan(&name); err != nil {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	if in.Confirm != name {
		fail(w, r, 400, "confirmation_required", "confirm must equal the application name", nil)
		return
	}
	var counts appDataCounts
	var active int64
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		if err := s.Store.Conn(txCtx).QueryRow(txCtx, `SELECT count(*) FROM tasks WHERE application_id=$1 AND status IN ('queued','running')`, appID).Scan(&active); err != nil {
			return err
		}
		if active > 0 {
			return fmt.Errorf("application has active tasks")
		}
		c, summaryErr := s.appDataSummary(txCtx, appID)
		if summaryErr != nil {
			return summaryErr
		}
		counts = c
		// Delete history and files inside the transaction. Task events and inputs cascade
		// with their task; file blobs are removed by the file store after commit.
		for _, query := range []string{
			`DELETE FROM webhook_deliveries WHERE application_id=$1`,
			`DELETE FROM files WHERE application_id=$1`,
			`DELETE FROM requests WHERE application_id=$1`,
			`DELETE FROM tasks WHERE application_id=$1`,
			`UPDATE sessions SET delete_requested=true WHERE application_id=$1 AND NOT delete_requested`,
		} {
			if _, err := s.Store.Conn(txCtx).Exec(txCtx, query, appID); err != nil {
				return err
			}
		}
		after, _ := json.Marshal(counts)
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "application.data.delete",
			ResourceType: "application",
			ResourceID:   appID,
			AppID:        appID,
			Summary:      "Deleted application data for " + name,
			After:        after,
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		if active > 0 {
			fail(w, r, 409, "application_busy", "application has queued or running tasks", nil)
			return
		}
		internalError(w, r)
		return
	}
	// Remove now-unreferenced blobs. Failure is recoverable by the periodic cleanup.
	if fs, e := s.fileStore(); e == nil {
		if e := fs.Cleanup(r.Context(), time.Now()); e != nil {
			// Do not roll back the committed metadata deletion; the worker retries cleanup.
			_ = e
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"application_id": appID,
		"deleted":        counts,
		"message":        "Application data deleted",
	})
}
