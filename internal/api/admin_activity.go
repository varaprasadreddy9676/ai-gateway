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
	_ "time/tzdata" // validate IANA zone names even on minimal images

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/auth"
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
	scopedApp, ok := resolveAppOwnerFilter(w, r, q.Get("application"))
	if !ok {
		return
	}
	filter := store.AdminTaskFilter{Status: q.Get("status"), Application: scopedApp, Account: q.Get("account"), Profile: q.Get("profile")}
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
	if id, ok := auth.IdentityFrom(r.Context()); ok && id.Role == auth.RoleAppOwner && filter.Application == "" {
		filtered := out[:0]
		for _, row := range out {
			var taskAppID string
			if err := s.Store.DB.QueryRow(r.Context(), `SELECT application_id FROM tasks WHERE id=$1`, row.ID).Scan(&taskAppID); err == nil && id.CanAccessApp(taskAppID) {
				filtered = append(filtered, row)
			}
		}
		out = filtered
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
	trace, err := s.Store.AdminTaskTrace(r.Context(), id)
	if err != nil {
		internalError(w, r)
		return
	}
	if trace.ApplicationID == nil || !checkAppAccess(w, r, *trace.ApplicationID) {
		return
	}
	events, err := s.Store.AdminTaskAllEvents(r.Context(), id)
	if err != nil {
		internalError(w, r)
		return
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
	accountIDs := []string{}
	for i := range events {
		events[i].Data = redactEvent(events[i].Data)
		var m map[string]any
		_ = json.Unmarshal(events[i].Data, &m)
		if id, ok := m["account_id"].(string); ok && id != "" {
			accountIDs = append(accountIDs, id)
		}
	}
	accountNames, err := s.Store.AdminAccountNames(r.Context(), accountIDs)
	if err != nil {
		internalError(w, r)
		return
	}
	for i := range events {
		var m map[string]any
		if json.Unmarshal(events[i].Data, &m) == nil {
			if id, ok := m["account_id"].(string); ok && accountNames[id] != "" {
				m["account_name"] = accountNames[id]
			}
			if events[i].Type == "attempt_failed" {
				for j := i + 1; j < len(events); j++ {
					if events[j].Type == "attempt_started" {
						var next map[string]any
						_ = json.Unmarshal(events[j].Data, &next)
						if id, ok := next["account_id"].(string); ok {
							m["retrying_on"] = accountNames[id]
						}
						break
					}
				}
			}
			events[i].Data, _ = json.Marshal(m)
		}
	}
	inlineFiles := []map[string]any{}
	var input struct {
		Instructions string `json:"instructions"`
		Files        []struct {
			Name string `json:"name"`
			Text string `json:"text"`
		} `json:"files"`
		FileIDs       []string `json:"file_ids"`
		UploadedFiles []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"uploaded_files"`
	}
	_ = json.Unmarshal(trace.Input, &input)
	for _, file := range input.Files {
		cleaned, _ := redactValue(file.Text).(string)
		body, truncated := truncateTraceText(cleaned, 64<<10)
		inlineFiles = append(inlineFiles, map[string]any{"name": file.Name, "size": len(file.Text), "text": body, "truncated": truncated})
	}
	var uploadedFiles []map[string]any
	if len(input.UploadedFiles) > 0 {
		for _, file := range input.UploadedFiles {
			uploadedFiles = append(uploadedFiles, map[string]any{"id": file.ID, "name": file.Name, "size": file.Size, "download_path": "/admin/v1/tasks/" + id + "/files/" + file.ID})
		}
	} else {
		uploadedFiles, err = s.Store.AdminTaskInputFiles(r.Context(), id, valueOrEmpty(trace.ApplicationID), input.FileIDs)
		if err != nil {
			internalError(w, r)
			return
		}
	}
	request := map[string]any{"application": map[string]any{"id": trace.ApplicationID, "name": trace.Application}, "profile": trace.Profile, "session_id": trace.SessionID, "idempotency_key": trace.IdempotencyKey, "instructions": redactValue(input.Instructions), "inline_files": inlineFiles, "uploaded_files": uploadedFiles, "output_schema": redactEvent(trace.OutputSchema), "submitted_at": trace.SubmittedAt, "client_request_id": trace.ClientRequestID}
	if trace.Workspace != nil && *trace.Workspace != "" {
		request["workspace"] = *trace.Workspace
	}
	var result struct {
		Text         string `json:"text"`
		Structured   any    `json:"structured"`
		InputTokens  int64  `json:"input_tokens"`
		OutputTokens int64  `json:"output_tokens"`
	}
	_ = json.Unmarshal(trace.Result, &result)
	result.Text, _ = redactValue(result.Text).(string)
	result.Structured = redactValue(result.Structured)
	response := map[string]any{"text": result.Text, "structured": result.Structured, "usage": map[string]int64{"input_tokens": result.InputTokens, "output_tokens": result.OutputTokens}, "error": redactEvent(trace.Error), "artifacts": artifactDownloads(id, artifacts)}
	timeline := buildAdminTimeline(events, trace.SubmittedAt)
	attemptTrace := buildAdminAttempts(events, attempts, accountNames)
	var resultValue any
	if len(trace.Result) > 0 {
		_ = json.Unmarshal(trace.Result, &resultValue)
		resultValue = redactValue(resultValue)
	}
	var tplRef any
	var tplRaw []byte
	if s.Store.DB.QueryRow(r.Context(), `SELECT input->'template' FROM tasks WHERE id=$1`, id).Scan(&tplRaw) == nil && len(tplRaw) > 0 && string(tplRaw) != "null" {
		_ = json.Unmarshal(tplRaw, &tplRef)
	}
	writeJSON(w, 200, map[string]any{"task": task.AdminTask, "template": tplRef, "request": request, "timeline": timeline, "events": events, "result": resultValue, "response": response, "result_summary": map[string]any{"input_tokens": result.InputTokens, "output_tokens": result.OutputTokens, "artifact_count": len(artifacts), "text_bytes": len(result.Text)}, "artifacts": artifacts, "attempts": attemptTrace})
}

func (s *Server) profileUsage(w http.ResponseWriter, r *http.Request) {
	from, to, err := parseAdminRange(r, 7*24*time.Hour)
	if err != nil {
		fail(w, r, 400, "invalid_filter", err.Error(), nil)
		return
	}
	filter := usageFilter(r)
	scopedApp, ok := resolveAppOwnerFilter(w, r, filter.Application)
	if !ok {
		return
	}
	filter.Application = scopedApp
	rows, err := s.Store.ProfileUsage(r.Context(), filter, from, to)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"from": from, "to": to, "profiles": rows})
}

func (s *Server) adminRequestDetails(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, r, 400, "invalid_request", "request id must be a positive integer", nil)
		return
	}
	var appID, appName, engine, accountID, accountName, model, taskID *string
	var profile, kind, status string
	var started time.Time
	var duration int64
	var errorData, requestBody, responseBody []byte
	var inputTokens, outputTokens, cachedRead, cachedWrite, cachedInput, reasoningTokens *int64
	var costMicros *int64
	var costUSD *float64
	var costBasis, usageSource string
	var reportedAt *time.Time
	err = s.Store.DB.QueryRow(r.Context(), `SELECT q.application_id,a.name,q.profile,q.kind,q.engine,q.account_id,c.name,q.model,q.task_id,q.started_at,q.duration_ms,q.status,q.error,q.input_tokens,q.output_tokens,q.cached_read_tokens,q.cached_write_tokens,COALESCE(q.cached_input_tokens,q.cached_read_tokens),q.reasoning_tokens,q.cost_micros,q.cost_usd,q.cost_basis,q.usage_source,q.reported_at,q.request_body,q.response_body FROM requests q LEFT JOIN applications a ON a.id=q.application_id LEFT JOIN accounts c ON c.id=q.account_id WHERE q.id=$1`, id).Scan(&appID, &appName, &profile, &kind, &engine, &accountID, &accountName, &model, &taskID, &started, &duration, &status, &errorData, &inputTokens, &outputTokens, &cachedRead, &cachedWrite, &cachedInput, &reasoningTokens, &costMicros, &costUSD, &costBasis, &usageSource, &reportedAt, &requestBody, &responseBody)
	if err == store.ErrNotFound {
		fail(w, r, 404, "not_found", "request not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if appID == nil || !checkAppAccess(w, r, *appID) {
		return
	}
	if costUSD == nil && costMicros != nil {
		usd := float64(*costMicros) / 1_000_000.0
		costUSD = &usd
	}
	out := map[string]any{"id": id, "application": map[string]any{"id": appID, "name": appName}, "profile": profile, "kind": kind, "engine": engine, "account": map[string]any{"id": accountID, "name": accountName}, "model": model, "task_id": taskID, "started_at": started, "duration_ms": duration, "status": status, "error": redactEvent(errorData), "usage": map[string]any{"input_tokens": inputTokens, "output_tokens": outputTokens, "cached_read_tokens": cachedRead, "cached_write_tokens": cachedWrite, "cached_input_tokens": cachedInput, "reasoning_tokens": reasoningTokens, "cost_micros": costMicros, "cost_usd": costUSD, "cost_basis": costBasis, "usage_source": usageSource, "reported_at": reportedAt}}
	if gatewayBodiesEnabled() {
		var request, response any
		if len(requestBody) > 0 {
			_ = json.Unmarshal(requestBody, &request)
			request = redactValue(request)
		}
		if len(responseBody) > 0 {
			_ = json.Unmarshal(responseBody, &response)
			response = redactValue(response)
		}
		out["request_body"] = request
		out["response_body"] = response
	}
	writeJSON(w, 200, out)
}

func valueOrEmpty(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
func truncateTraceText(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	end := limit
	for end > 0 && (s[end]&0xc0) == 0x80 {
		end--
	}
	return s[:end], true
}
func artifactDownloads(taskID string, artifacts []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(artifacts))
	for _, a := range artifacts {
		c := map[string]any{}
		for k, v := range a {
			c[k] = v
		}
		if id, ok := a["id"].(string); ok && id != "" {
			c["download_path"] = "/admin/v1/tasks/" + taskID + "/files/" + id
		}
		out = append(out, c)
	}
	return out
}
func buildAdminTimeline(events []store.AdminTaskEvent, submitted time.Time) []map[string]any {
	out := []map[string]any{}
	attempt := 0
	for i := 0; i < len(events); i++ {
		e := events[i]
		var data any
		_ = json.Unmarshal(e.Data, &data)
		if e.Type == "attempt_started" {
			attempt++
		}
		item := map[string]any{"timestamp": e.CreatedAt, "type": e.Type, "attempt": attempt, "data": data, "offset_ms": e.CreatedAt.Sub(submitted).Milliseconds()}
		if e.Type == "delta" {
			txt := traceEventText(data)
			count := 1
			end := e.CreatedAt
			j := i + 1
			for j < len(events) && events[j].Type == "delta" {
				var next any
				_ = json.Unmarshal(events[j].Data, &next)
				txt += traceEventText(next)
				count++
				end = events[j].CreatedAt
				j++
			}
			item["data"] = map[string]any{"text": txt, "count": count, "started_at": e.CreatedAt, "ended_at": end}
			i = j - 1
		}
		out = append(out, item)
	}
	return out
}
func traceEventText(v any) string {
	if m, ok := v.(map[string]any); ok {
		for _, key := range []string{"text", "content", "delta"} {
			if s, ok := m[key].(string); ok {
				return s
			}
		}
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func buildAdminAttempts(events []store.AdminTaskEvent, raw []json.RawMessage, accountNames map[string]string) []map[string]any {
	out := []map[string]any{}
	current := -1
	for _, event := range events {
		var d map[string]any
		_ = json.Unmarshal(event.Data, &d)
		if event.Type == "attempt_started" {
			current++
			attempt := map[string]any{"attempt": current + 1, "engine": d["engine"], "model": d["model"], "effort": d["effort"], "speed": d["speed"], "account_id": d["account_id"], "account": d["account_name"], "started_at": event.CreatedAt, "status": "running"}
			out = append(out, attempt)
			continue
		}
		if current < 0 || current >= len(out) {
			continue
		}
		a := out[current]
		for _, key := range []string{"exit_code", "input_tokens", "output_tokens", "tokens", "effort", "speed"} {
			if value, ok := d[key]; ok {
				a[key] = value
			}
		}
		if event.Type == "attempt_failed" {
			a["status"] = "failed"
			a["error"] = redactValue(d["error"])
			a["ended_at"] = event.CreatedAt
		}
		if event.Type == "result" {
			a["status"] = "succeeded"
			a["ended_at"] = event.CreatedAt
			if v, ok := d["input_tokens"]; ok {
				a["input_tokens"] = v
			}
			if v, ok := d["output_tokens"]; ok {
				a["output_tokens"] = v
			}
		}
		if event.Type == "failed" || event.Type == "timed_out" || event.Type == "cancelled" {
			a["status"] = event.Type
			a["error"] = redactValue(d["message"])
			a["ended_at"] = event.CreatedAt
		}
	}
	for _, a := range out {
		if start, ok := a["started_at"].(time.Time); ok {
			if end, ok := a["ended_at"].(time.Time); ok {
				a["duration_ms"] = end.Sub(start).Milliseconds()
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, item := range raw {
		var a map[string]any
		if json.Unmarshal(item, &a) == nil {
			if accountID, ok := a["account_id"].(string); ok && accountNames[accountID] != "" {
				a["account"] = accountNames[accountID]
			}
			out = append(out, a)
		}
	}
	return out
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
	s.enqueueWebhook(r.Context(), id)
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
	// Buckets use UTC unless an IANA zone is requested; intervals are half-open [from, to).
	tz := r.URL.Query().Get("timezone")
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		fail(w, r, 400, "invalid_filter", "timezone must be an IANA zone name such as UTC or Asia/Kolkata", nil)
		return
	}
	out, err := s.Store.ActivitySeriesIn(r.Context(), from, to, bucket, tz, limit, offset)
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, map[string]any{"data": out, "bucket": bucket, "timezone": tz, "from": from, "to": to, "limit": limit, "offset": offset})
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
	if !checkAppAccess(w, r, id) {
		return
	}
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
	spend, err := s.Store.ApplicationMonthSpendDetailed(r.Context(), id)
	if err != nil {
		internalError(w, r)
		return
	}
	var remaining any
	if app.BudgetUSD > 0 {
		left := app.BudgetUSD - spend.SpentUSD
		if left < 0 {
			left = 0
		}
		remaining = left
	}
	writeJSON(w, 200, map[string]any{
		"application":               app,
		"allowed_accounts":          accounts,
		"keys":                      keys,
		"request_volume_7d":         volume,
		"last_activity":             lastActivity,
		"budget_spent_usd":          spend.SpentUSD,
		"budget_spend_micros":       spend.SpentMicros,
		"budget_basis":              spend.Basis,
		"budget_included_estimated": spend.IncludedEstimated,
		"budget_remaining_usd":      remaining,
	})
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
			if (strings.Contains(lower, "token") && !isUsageTokenCount(lower, item)) || strings.Contains(lower, "secret") || strings.Contains(lower, "password") || strings.Contains(lower, "authorization") || strings.Contains(lower, "api_key") || strings.Contains(lower, "apikey") || strings.Contains(lower, "credential") || strings.Contains(lower, "user_code") || strings.Contains(lower, "verification_url") {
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

func isUsageTokenCount(key string, value any) bool {
	switch key {
	case "input_tokens", "output_tokens", "total_tokens", "prompt_tokens", "completion_tokens":
		switch value.(type) {
		case float64, int, int64, json.Number:
			return true
		}
	}
	return false
}

func strconvAtoi(v string) (int, error) { return strconv.Atoi(v) }
