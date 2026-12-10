package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

const adminPageMax = 1000

var credentialPattern = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/-]+=*|\b(gwk_)[A-Za-z0-9_-]{8,}|\b(sk-)[A-Za-z0-9_-]{8,}`)
var labeledCredentialPattern = regexp.MustCompile(`(?i)((?:api[_-]?key|secret|password|access[_-]?token|refresh[_-]?token)\s*[:=]\s*["']?)[^\s,"'}]+`)

func page(r *http.Request) (int, int, error) {
	limit, offset := 100, 0
	var err error
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err = strconvAtoi(raw)
		if err != nil || limit < 1 || limit > adminPageMax {
			return 0, 0, fmt.Errorf("limit must be between 1 and %d", adminPageMax)
		}
	}
	if raw := r.URL.Query().Get("offset"); raw != "" {
		offset, err = strconvAtoi(raw)
		if err != nil || offset < 0 {
			return 0, 0, fmt.Errorf("offset must be non-negative")
		}
	}
	return limit, offset, nil
}

func parseAdminRange(r *http.Request, defaultDuration time.Duration) (time.Time, time.Time, error) {
	q := r.URL.Query()
	now := time.Now().UTC()
	from := now.Add(-defaultDuration)
	to := now
	if raw := q.Get("from"); raw != "" {
		v, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("from must be RFC3339")
		}
		from = v.UTC()
	}
	if raw := q.Get("to"); raw != "" {
		v, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("to must be RFC3339")
		}
		to = v.UTC()
	}
	if !from.Before(to) {
		return time.Time{}, time.Time{}, fmt.Errorf("from must be before to")
	}
	if to.Sub(from) > 366*24*time.Hour {
		return time.Time{}, time.Time{}, fmt.Errorf("time range cannot exceed 366 days")
	}
	return from, to, nil
}

func (s *Server) adminTasks(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := page(r)
	if err != nil {
		fail(w, r, 400, "invalid_filter", err.Error(), nil)
		return
	}
	from, to, err := parseAdminRange(r, 7*24*time.Hour)
	if err != nil {
		fail(w, r, 400, "invalid_filter", err.Error(), nil)
		return
	}
	q := r.URL.Query()
	filter := store.AdminTaskFilter{Status: q.Get("status"), Application: q.Get("application"), Account: q.Get("account"), Profile: q.Get("profile")}
	if q.Get("from") != "" {
		filter.From = from.Format(time.RFC3339Nano)
	}
	if q.Get("to") != "" {
		filter.To = to.Format(time.RFC3339Nano)
	}
	out, err := s.Store.ListAdminTasks(r.Context(), filter, limit, offset)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"data": out, "limit": limit, "offset": offset})
}

func (s *Server) adminTaskDetails(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	task, err := s.Store.AdminTaskByID(r.Context(), id)
	if err == store.ErrNotFound {
		fail(w, r, 404, "not_found", "task not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	limit, offset, err := page(r)
	if err != nil {
		fail(w, r, 400, "invalid_filter", err.Error(), nil)
		return
	}
	events, err := s.Store.AdminTaskEvents(r.Context(), id, limit, offset)
	if err != nil {
		internalError(w, r)
		return
	}
	for i := range events {
		events[i].Data = redactEvent(events[i].Data)
	}
	artifacts, err := s.Store.AdminTaskArtifacts(r.Context(), id)
	if err != nil {
		internalError(w, r)
		return
	}
	attempts, err := s.Store.AdminTaskAttempts(r.Context(), id)
	if err != nil {
		internalError(w, r)
		return
	}
	var resultSummary any
	if len(task.Result) > 0 {
		var result struct {
			Text         string            `json:"text"`
			InputTokens  int64             `json:"input_tokens"`
			OutputTokens int64             `json:"output_tokens"`
			Files        []json.RawMessage `json:"files"`
		}
		if json.Unmarshal(task.Result, &result) == nil {
			resultSummary = map[string]any{"input_tokens": result.InputTokens, "output_tokens": result.OutputTokens, "artifact_count": len(result.Files), "text_bytes": len(result.Text)}
		}
	}
	writeJSON(w, 200, map[string]any{"task": task.AdminTask, "events": events, "events_limit": limit, "events_offset": offset, "result_summary": resultSummary, "artifacts": artifacts, "attempts": attempts})
}

func (s *Server) adminCancelTask(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	tx, err := s.Store.DB.Begin(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), `UPDATE tasks SET status='cancelled',finished_at=now(),heartbeat_at=NULL WHERE id=$1 AND status IN ('queued','running')`, id)
	if err != nil {
		internalError(w, r)
		return
	}
	if tag.RowsAffected() == 0 {
		var found bool
		if err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1)`, id).Scan(&found); err != nil {
			internalError(w, r)
			return
		}
		if err = tx.Commit(r.Context()); err != nil {
			internalError(w, r)
			return
		}
		if found {
			fail(w, r, 409, "task_not_active", "task is already finished", nil)
		} else {
			fail(w, r, 404, "not_found", "task not found", nil)
		}
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO task_events(task_id,type,data) VALUES($1,'cancelled','{}')`, id); err != nil {
		internalError(w, r)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		internalError(w, r)
		return
	}
	task, err := s.Store.AdminTaskByID(r.Context(), id)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"task": task.AdminTask})
}

func (s *Server) activitySeries(w http.ResponseWriter, r *http.Request) {
	bucket := r.URL.Query().Get("bucket")
	if bucket == "" {
		bucket = "hour"
	}
	if bucket != "hour" && bucket != "day" {
		fail(w, r, 400, "invalid_filter", "bucket must be hour or day", nil)
		return
	}
	from, to, err := parseAdminRange(r, 7*24*time.Hour)
	if err != nil {
		fail(w, r, 400, "invalid_filter", err.Error(), nil)
		return
	}
	limit, offset, err := page(r)
	if err != nil {
		fail(w, r, 400, "invalid_filter", err.Error(), nil)
		return
	}
	out, err := s.Store.ActivitySeries(r.Context(), from, to, bucket, limit, offset)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"data": out, "bucket": bucket, "from": from, "to": to, "limit": limit, "offset": offset})
}

func (s *Server) accountDetails(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	a, applications, recent, active, lastCheck, engineVersion, err := s.Store.AccountDetails(r.Context(), id)
	if err == store.ErrNotFound {
		fail(w, r, 404, "not_found", "account not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	var loginExpiry any
	if value, ok := a.LoginExpiresAt.(time.Time); ok {
		loginExpiry = value
	}
	var check any
	if lastCheck != nil {
		check = *lastCheck
	}
	var version any
	if engineVersion != "" {
		version = engineVersion
	}
	writeJSON(w, 200, map[string]any{"account": a, "applications": applications, "recent_requests": recent, "active_tasks": active, "login_expires_at": loginExpiry, "last_health_check": check, "engine_version": version})
}

func (s *Server) applicationDetails(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	app, accounts, keys, volume, last, err := s.Store.ApplicationDetails(r.Context(), id)
	if err == store.ErrNotFound {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	var lastActivity any
	if last != nil {
		lastActivity = *last
	}
	writeJSON(w, 200, map[string]any{"application": app, "allowed_accounts": accounts, "keys": keys, "request_volume_7d": volume, "last_activity": lastActivity})
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	from, to, err := parseAdminRange(r, 7*24*time.Hour)
	if err != nil {
		fail(w, r, 400, "invalid_filter", err.Error(), nil)
		return
	}
	var requests, failures int64
	if err = s.Store.DB.QueryRow(r.Context(), `SELECT count(*),count(*) FILTER(WHERE status<>'succeeded') FROM requests WHERE started_at >= $1 AND started_at < $2`, from, to).Scan(&requests, &failures); err != nil {
		internalError(w, r)
		return
	}
	var queued, active, connected int64
	if err = s.Store.DB.QueryRow(r.Context(), `SELECT count(*) FILTER(WHERE status='queued'),count(*) FILTER(WHERE status='running') FROM tasks`).Scan(&queued, &active); err != nil {
		internalError(w, r)
		return
	}
	if err = s.Store.DB.QueryRow(r.Context(), `SELECT count(*) FROM accounts WHERE enabled AND health IN ('healthy','up')`).Scan(&connected); err != nil {
		internalError(w, r)
		return
	}
	var successRate any
	if requests > 0 {
		successRate = float64(requests-failures) / float64(requests)
	}
	issues := []map[string]any{}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT id,name,login_expires_at FROM accounts WHERE enabled AND login_expires_at IS NOT NULL AND login_expires_at <= now() ORDER BY id`)
	if err != nil {
		internalError(w, r)
		return
	}
	for rows.Next() {
		var id, name string
		var expiry time.Time
		if err := rows.Scan(&id, &name, &expiry); err != nil {
			rows.Close()
			internalError(w, r)
			return
		}
		issues = append(issues, map[string]any{"type": "login_expired", "account_id": id, "account": name, "at": expiry})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		internalError(w, r)
		return
	}
	rows.Close()
	rows, err = s.Store.DB.Query(r.Context(), `SELECT id,name,cooldown_until FROM accounts WHERE enabled AND cooldown_until>now() ORDER BY id`)
	if err != nil {
		internalError(w, r)
		return
	}
	for rows.Next() {
		var id, name string
		var until time.Time
		if err := rows.Scan(&id, &name, &until); err != nil {
			rows.Close()
			internalError(w, r)
			return
		}
		issues = append(issues, map[string]any{"type": "account_cooldown", "account_id": id, "account": name, "until": until})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		internalError(w, r)
		return
	}
	rows.Close()
	var workerLast *time.Time
	var heartbeat time.Time
	heartbeatErr := s.Store.DB.QueryRow(r.Context(), `SELECT last_seen FROM services_heartbeat WHERE name='worker'`).Scan(&heartbeat)
	workerOffline := heartbeatErr != nil || time.Since(heartbeat) > 45*time.Second
	if heartbeatErr == nil {
		workerLast = &heartbeat
	}
	if workerOffline {
		issues = append(issues, map[string]any{"type": "worker_offline", "last_heartbeat": workerLast})
	}
	var bifrostStatus any
	if s.ModelGW != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		healthErr := s.ModelGW.Health(ctx)
		cancel()
		if healthErr != nil {
			bifrostStatus = "unreachable"
			issues = append(issues, map[string]any{"type": "bifrost_unreachable"})
		} else {
			bifrostStatus = "reachable"
		}
	} else {
		bifrostStatus = nil
	}
	limit, offset, err := page(r)
	if err != nil {
		fail(w, r, 400, "invalid_filter", err.Error(), nil)
		return
	}
	allIssues := issues
	if offset >= len(issues) {
		issues = []map[string]any{}
	} else {
		end := offset + limit
		if end > len(issues) {
			end = len(issues)
		}
		issues = issues[offset:end]
	}
	writeJSON(w, 200, map[string]any{"from": from, "to": to, "requests": requests, "failures": failures, "success_rate": successRate, "active_tasks": active, "queued_tasks": queued, "connected_accounts": connected, "worker_last_heartbeat": workerLast, "bifrost_status": bifrostStatus, "issues": issues, "issues_total": len(allIssues), "limit": limit, "offset": offset})
}

func redactEvent(raw json.RawMessage) json.RawMessage {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return json.RawMessage(`null`)
	}
	value = redactValue(value)
	out, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`null`)
	}
	return out
}
func redactValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, item := range value {
			lower := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "-", "_"), " ", "_"))
			if strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "password") || strings.Contains(lower, "authorization") || strings.Contains(lower, "api_key") || strings.Contains(lower, "apikey") || strings.Contains(lower, "credential") || strings.Contains(lower, "user_code") || strings.Contains(lower, "verification_url") {
				out[key] = "[REDACTED]"
			} else {
				out[key] = redactValue(item)
			}
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = redactValue(item)
		}
		return out
	case string:
		value = credentialPattern.ReplaceAllString(value, "$1[REDACTED]")
		return labeledCredentialPattern.ReplaceAllString(value, "$1[REDACTED]")
	default:
		return v
	}
}

func strconvAtoi(v string) (int, error) { return strconv.Atoi(v) }
