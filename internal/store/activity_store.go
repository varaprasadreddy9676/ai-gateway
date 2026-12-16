package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

type AdminTaskFilter struct {
	Status, Application, Account, Profile, From, To string
}

type AdminTask struct {
	ID          string     `json:"id"`
	Application *string    `json:"application"`
	Profile     string     `json:"profile"`
	Engine      *string    `json:"engine"`
	Account     *string    `json:"account"`
	Status      string     `json:"status"`
	Attempt     int        `json:"attempt"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	DurationMS  *int64     `json:"duration_ms"`
}

type AdminTaskDetail struct {
	AdminTask
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

// AdminTaskTrace contains the full operator-facing request and response context.
type AdminTaskTrace struct {
	ApplicationID   *string         `json:"application_id"`
	Application     *string         `json:"application"`
	Profile         string          `json:"profile"`
	SessionID       *string         `json:"session_id"`
	Workspace       *string         `json:"workspace,omitempty"`
	IdempotencyKey  *string         `json:"idempotency_key"`
	ClientRequestID *string         `json:"client_request_id"`
	Input           json.RawMessage `json:"input"`
	OutputSchema    json.RawMessage `json:"output_schema"`
	SubmittedAt     time.Time       `json:"submitted_at"`
	Result          json.RawMessage `json:"result"`
	Error           json.RawMessage `json:"error"`
}

func (s *Store) AdminTaskTrace(ctx context.Context, id string) (AdminTaskTrace, error) {
	var v AdminTaskTrace
	err := s.DB.QueryRow(ctx, `SELECT t.application_id,a.name,t.profile,t.session_id,t.workspace,t.idempotency_key,t.client_request_id,
		t.input,COALESCE(t.output_schema,'null'::jsonb),t.created_at,t.result,t.error
		FROM tasks t LEFT JOIN applications a ON a.id=t.application_id WHERE t.id=$1`, id).
		Scan(&v.ApplicationID, &v.Application, &v.Profile, &v.SessionID, &v.Workspace, &v.IdempotencyKey, &v.ClientRequestID, &v.Input, &v.OutputSchema, &v.SubmittedAt, &v.Result, &v.Error)
	return v, err
}

func (s *Store) AdminTaskInputFiles(ctx context.Context, taskID, appID string, ids []string) ([]map[string]any, error) {
	rows, err := s.DB.Query(ctx, `SELECT f.id,f.name,f.size FROM unnest($1::text[]) WITH ORDINALITY u(id,ord)
		JOIN files f ON f.id=u.id AND f.application_id=$2 AND f.kind='input' ORDER BY u.ord`, ids, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name string
		var size int64
		if err := rows.Scan(&id, &name, &size); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "size": size, "download_path": "/admin/v1/tasks/" + taskID + "/files/" + id})
	}
	return out, rows.Err()
}

func (s *Store) AdminAccountNames(ctx context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.Query(ctx, `SELECT id,name FROM accounts WHERE id=ANY($1::text[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

type AdminTaskEvent struct {
	ID        int64           `json:"id"`
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
}

type ActivityBucket struct {
	Bucket       time.Time `json:"bucket"`
	Requests     int64     `json:"requests"`
	Failures     int64     `json:"failures"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
}

type AdminRecentRequest struct {
	ID         int64           `json:"id"`
	Profile    string          `json:"profile"`
	Kind       string          `json:"kind"`
	Engine     *string         `json:"engine"`
	AccountID  *string         `json:"account_id"`
	TaskID     *string         `json:"task_id"`
	StartedAt  time.Time       `json:"started_at"`
	DurationMS int64           `json:"duration_ms"`
	Status     string          `json:"status"`
	Error      json.RawMessage `json:"error,omitempty"`
}

type AdminApplicationKey struct {
	ID         string     `json:"id"`
	Prefix     string     `json:"prefix"`
	CreatedAt  *time.Time `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

func (s *Store) ListAdminTasks(ctx context.Context, f AdminTaskFilter, limit, offset int) ([]AdminTask, error) {
	rows, err := s.DB.Query(ctx, `SELECT t.id,t.application_id,t.profile,t.engine,t.account_id,t.status,t.attempt,t.created_at,t.started_at,t.finished_at,
		CASE WHEN t.started_at IS NULL THEN NULL WHEN t.finished_at IS NOT NULL THEN greatest(0,(extract(epoch FROM (t.finished_at-t.started_at))*1000)::bigint) WHEN t.status='running' THEN greatest(0,(extract(epoch FROM (now()-t.started_at))*1000)::bigint) ELSE NULL END
		FROM tasks t WHERE ($1='' OR t.status=$1) AND ($2='' OR t.application_id=$2) AND ($3='' OR t.account_id=$3) AND ($4='' OR t.profile=$4)
		AND ($5='' OR t.created_at >= $5::timestamptz) AND ($6='' OR t.created_at < $6::timestamptz)
		ORDER BY t.created_at DESC,t.id DESC LIMIT $7 OFFSET $8`, f.Status, f.Application, f.Account, f.Profile, f.From, f.To, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminTask{}
	for rows.Next() {
		var v AdminTask
		if err := rows.Scan(&v.ID, &v.Application, &v.Profile, &v.Engine, &v.Account, &v.Status, &v.Attempt, &v.CreatedAt, &v.StartedAt, &v.FinishedAt, &v.DurationMS); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) AdminTaskByID(ctx context.Context, id string) (AdminTaskDetail, error) {
	var v AdminTaskDetail
	var result, errorData []byte
	err := s.DB.QueryRow(ctx, `SELECT t.id,t.application_id,t.profile,t.engine,t.account_id,t.status,t.attempt,t.created_at,t.started_at,t.finished_at,
		CASE WHEN t.started_at IS NULL THEN NULL WHEN t.finished_at IS NOT NULL THEN greatest(0,(extract(epoch FROM (t.finished_at-t.started_at))*1000)::bigint) WHEN t.status='running' THEN greatest(0,(extract(epoch FROM (now()-t.started_at))*1000)::bigint) ELSE NULL END,
		t.result,t.error FROM tasks t WHERE t.id=$1`, id).Scan(&v.ID, &v.Application, &v.Profile, &v.Engine, &v.Account, &v.Status, &v.Attempt, &v.CreatedAt, &v.StartedAt, &v.FinishedAt, &v.DurationMS, &result, &errorData)
	if err != nil {
		return v, err
	}
	v.Result = result
	v.Error = errorData
	return v, nil
}

func (s *Store) AdminTaskEvents(ctx context.Context, id string, limit, offset int) ([]AdminTaskEvent, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,type,data,created_at FROM task_events WHERE task_id=$1 ORDER BY id LIMIT $2 OFFSET $3`, id, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminTaskEvent{}
	for rows.Next() {
		var v AdminTaskEvent
		if err := rows.Scan(&v.ID, &v.Type, &v.Data, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) AdminTaskAllEvents(ctx context.Context, id string) ([]AdminTaskEvent, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,type,data,created_at FROM task_events WHERE task_id=$1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminTaskEvent{}
	for rows.Next() {
		var v AdminTaskEvent
		if err := rows.Scan(&v.ID, &v.Type, &v.Data, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) AdminTaskArtifacts(ctx context.Context, id string) ([]map[string]any, error) {
	rows, err := s.DB.Query(ctx, `SELECT id,name,size,content_type,sha256,created_at,expires_at FROM files WHERE task_id=$1 AND kind='artifact' ORDER BY created_at,id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, contentType, sha string
		var size int64
		var created, expires time.Time
		if err := rows.Scan(&id, &name, &size, &contentType, &sha, &created, &expires); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "size": size, "content_type": contentType, "sha256": sha, "created_at": created, "expires_at": expires})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var result []byte
	if err := s.DB.QueryRow(ctx, `SELECT result FROM tasks WHERE id=$1`, id).Scan(&result); err != nil {
		return nil, err
	}
	var summary struct {
		Files []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"files"`
	}
	if len(result) > 0 {
		if err := json.Unmarshal(result, &summary); err != nil {
			return nil, err
		}
	}
	known := make(map[string]bool, len(out))
	for _, artifact := range out {
		known[fmt.Sprintf("%v:%v", artifact["name"], artifact["size"])] = true
	}
	for _, artifact := range summary.Files {
		key := fmt.Sprintf("%s:%d", artifact.Name, artifact.Size)
		if known[key] {
			continue
		}
		known[key] = true
		out = append(out, map[string]any{"id": nil, "name": artifact.Name, "size": artifact.Size, "content_type": nil, "sha256": nil, "created_at": nil, "expires_at": nil})
	}
	return out, nil
}

func (s *Store) AdminTaskAttempts(ctx context.Context, id string) ([]json.RawMessage, error) {
	var raw []byte
	err := s.DB.QueryRow(ctx, `SELECT COALESCE(r.attempts,'[]'::jsonb) FROM tasks t LEFT JOIN requests r ON r.task_id=t.id WHERE t.id=$1`, id).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var out []json.RawMessage
	if err = json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []json.RawMessage{}
	}
	return out, nil
}

// ActivitySeries buckets requests in UTC. See ActivitySeriesIn for local reports.
func (s *Store) ActivitySeries(ctx context.Context, from, to time.Time, bucket string, limit, offset int) ([]ActivityBucket, error) {
	return s.ActivitySeriesIn(ctx, from, to, bucket, "UTC", limit, offset)
}

// ActivitySeriesIn returns zero-filled buckets for the half-open interval [from, to). Bucket
// boundaries and request grouping both use the IANA zone tz, never the database session zone.
// Hour buckets are fixed 1-hour steps starting on the zone's local hour boundary. Day buckets
// start at local midnight, so a day that crosses a daylight-saving change is 23 or 25 hours long.
func (s *Store) ActivitySeriesIn(ctx context.Context, from, to time.Time, bucket, tz string, limit, offset int) ([]ActivityBucket, error) {
	query := `WITH buckets AS (
		SELECT generate_series(date_trunc('hour',$1::timestamptz,$3),date_trunc('hour',$2::timestamptz,$3),interval '1 hour') AS bucket
	), totals AS (
		SELECT date_trunc('hour',started_at,$3) AS bucket,count(*) AS requests,count(*) FILTER(WHERE status<>'succeeded') AS failures,
			coalesce(sum(input_tokens),0) AS input_tokens,coalesce(sum(output_tokens),0) AS output_tokens
		FROM requests WHERE started_at >= $1 AND started_at < $2 GROUP BY 1
	) SELECT b.bucket,coalesce(t.requests,0),coalesce(t.failures,0),coalesce(t.input_tokens,0),coalesce(t.output_tokens,0)
		FROM buckets b LEFT JOIN totals t USING(bucket) WHERE b.bucket < $2 ORDER BY b.bucket LIMIT $4 OFFSET $5`
	if bucket == "day" {
		query = `WITH buckets AS (
			SELECT g AT TIME ZONE $3 AS bucket FROM generate_series(date_trunc('day',$1::timestamptz AT TIME ZONE $3),date_trunc('day',$2::timestamptz AT TIME ZONE $3),interval '1 day') g
		), totals AS (
			SELECT date_trunc('day',started_at AT TIME ZONE $3) AT TIME ZONE $3 AS bucket,count(*) AS requests,count(*) FILTER(WHERE status<>'succeeded') AS failures,
				coalesce(sum(input_tokens),0) AS input_tokens,coalesce(sum(output_tokens),0) AS output_tokens
			FROM requests WHERE started_at >= $1 AND started_at < $2 GROUP BY 1
		) SELECT b.bucket,coalesce(t.requests,0),coalesce(t.failures,0),coalesce(t.input_tokens,0),coalesce(t.output_tokens,0)
			FROM buckets b LEFT JOIN totals t USING(bucket) WHERE b.bucket < $2 ORDER BY b.bucket LIMIT $4 OFFSET $5`
	}
	rows, err := s.DB.Query(ctx, query, from, to, tz, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ActivityBucket{}
	for rows.Next() {
		var v ActivityBucket
		if err := rows.Scan(&v.Bucket, &v.Requests, &v.Failures, &v.InputTokens, &v.OutputTokens); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) AccountDetails(ctx context.Context, id string) (Account, []Application, []AdminRecentRequest, []AdminTask, *time.Time, string, error) {
	var a Account
	err := s.DB.QueryRow(ctx, `SELECT id,name,engine,auth_method,config,state_volume,enabled,max_concurrency,health,health_detail,cooldown_until,group_name,created_at,login_expires_at,engine_version FROM accounts WHERE id=$1`, id).Scan(&a.ID, &a.Name, &a.Engine, &a.AuthMethod, &a.Config, &a.StateVolume, &a.Enabled, &a.MaxConcurrency, &a.Health, &a.HealthDetail, &a.CooldownUntil, &a.GroupName, &a.CreatedAt, &a.LoginExpiresAt, &a.EngineVersion)
	if err != nil {
		return a, nil, nil, nil, nil, "", err
	}
	apps, err := s.DB.Query(ctx, `SELECT a.id,a.name,a.group_name,a.disabled,a.allow_workspaces FROM applications a JOIN application_accounts aa ON aa.application_id=a.id WHERE aa.account_id=$1 ORDER BY a.name,a.id`, id)
	if err != nil {
		return a, nil, nil, nil, nil, "", err
	}
	assigned := []Application{}
	for apps.Next() {
		var v Application
		if err := apps.Scan(&v.ID, &v.Name, &v.GroupName, &v.Disabled, &v.AllowWorkspaces); err != nil {
			apps.Close()
			return a, nil, nil, nil, nil, "", err
		}
		assigned = append(assigned, v)
	}
	if err := apps.Err(); err != nil {
		apps.Close()
		return a, nil, nil, nil, nil, "", err
	}
	apps.Close()
	reqRows, err := s.DB.Query(ctx, `SELECT id,profile,kind,engine,account_id,task_id,started_at,duration_ms,status,error FROM requests WHERE account_id=$1 ORDER BY started_at DESC,id DESC LIMIT 20`, id)
	if err != nil {
		return a, nil, nil, nil, nil, "", err
	}
	recent := []AdminRecentRequest{}
	for reqRows.Next() {
		var v AdminRecentRequest
		if err := reqRows.Scan(&v.ID, &v.Profile, &v.Kind, &v.Engine, &v.AccountID, &v.TaskID, &v.StartedAt, &v.DurationMS, &v.Status, &v.Error); err != nil {
			reqRows.Close()
			return a, nil, nil, nil, nil, "", err
		}
		recent = append(recent, v)
	}
	if err := reqRows.Err(); err != nil {
		reqRows.Close()
		return a, nil, nil, nil, nil, "", err
	}
	reqRows.Close()
	taskRows, err := s.DB.Query(ctx, `SELECT id,application_id,profile,engine,account_id,status,attempt,created_at,started_at,finished_at,CASE WHEN started_at IS NULL THEN NULL ELSE greatest(0,(extract(epoch FROM(now()-started_at))*1000)::bigint) END FROM tasks WHERE account_id=$1 AND status IN ('queued','running') ORDER BY created_at DESC,id DESC`, id)
	if err != nil {
		return a, nil, nil, nil, nil, "", err
	}
	active := []AdminTask{}
	for taskRows.Next() {
		var v AdminTask
		if err := taskRows.Scan(&v.ID, &v.Application, &v.Profile, &v.Engine, &v.Account, &v.Status, &v.Attempt, &v.CreatedAt, &v.StartedAt, &v.FinishedAt, &v.DurationMS); err != nil {
			taskRows.Close()
			return a, nil, nil, nil, nil, "", err
		}
		active = append(active, v)
	}
	if err := taskRows.Err(); err != nil {
		taskRows.Close()
		return a, nil, nil, nil, nil, "", err
	}
	taskRows.Close()
	var lastCheck *time.Time
	_ = s.DB.QueryRow(ctx, `SELECT updated_at FROM account_jobs WHERE account_id=$1 AND kind='check' ORDER BY updated_at DESC LIMIT 1`, id).Scan(&lastCheck)
	var engineVersion string
	_ = s.DB.QueryRow(ctx, `SELECT version FROM engine_versions WHERE engine=$1`, a.Engine).Scan(&engineVersion)
	if engineVersion == "" && a.EngineVersion != nil {
		engineVersion = *a.EngineVersion
	}
	return a, assigned, recent, active, lastCheck, engineVersion, nil
}

func (s *Store) ApplicationDetails(ctx context.Context, id string) (Application, []Account, []AdminApplicationKey, UsageSummary, *time.Time, error) {
	var app Application
	err := s.DB.QueryRow(ctx, `SELECT id,name,group_name,disabled,allow_workspaces,allow_workspace_writes,max_inflight,priority,webhook_url,webhook_secret_enc IS NOT NULL,budget_usd,budget_alert_pct,budget_basis,workspace_access_mode,workspace_runner_uid,workspace_runner_gid,payload_retention_seconds FROM applications WHERE id=$1`, id).Scan(&app.ID, &app.Name, &app.GroupName, &app.Disabled, &app.AllowWorkspaces, &app.AllowWorkspaceWrites, &app.MaxInflight, &app.Priority, &app.WebhookURL, &app.WebhookSecretSet, &app.BudgetUSD, &app.BudgetAlertPct, &app.BudgetBasis, &app.WorkspaceAccessMode, &app.WorkspaceRunnerUID, &app.WorkspaceRunnerGID, &app.PayloadRetentionSeconds)
	if err != nil {
		return app, nil, nil, UsageSummary{}, nil, err
	}
	rows, err := s.DB.Query(ctx, `SELECT a.id,a.name,a.engine,a.auth_method,a.config,a.state_volume,a.enabled,a.max_concurrency,a.health,a.health_detail,a.cooldown_until,a.group_name,a.created_at,a.login_expires_at,a.engine_version FROM accounts a JOIN application_accounts aa ON aa.account_id=a.id WHERE aa.application_id=$1 ORDER BY a.name,a.id`, id)
	if err != nil {
		return app, nil, nil, UsageSummary{}, nil, err
	}
	accounts := []Account{}
	for rows.Next() {
		var v Account
		if err := rows.Scan(&v.ID, &v.Name, &v.Engine, &v.AuthMethod, &v.Config, &v.StateVolume, &v.Enabled, &v.MaxConcurrency, &v.Health, &v.HealthDetail, &v.CooldownUntil, &v.GroupName, &v.CreatedAt, &v.LoginExpiresAt, &v.EngineVersion); err != nil {
			rows.Close()
			return app, nil, nil, UsageSummary{}, nil, err
		}
		accounts = append(accounts, v)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return app, nil, nil, UsageSummary{}, nil, err
	}
	rows.Close()
	keyRows, err := s.DB.Query(ctx, `SELECT id,prefix,last_used_at,revoked_at FROM app_keys WHERE application_id=$1 ORDER BY id`, id)
	if err != nil {
		return app, nil, nil, UsageSummary{}, nil, err
	}
	keys := []AdminApplicationKey{}
	for keyRows.Next() {
		var v AdminApplicationKey
		if err := keyRows.Scan(&v.ID, &v.Prefix, &v.LastUsedAt, &v.RevokedAt); err != nil {
			keyRows.Close()
			return app, nil, nil, UsageSummary{}, nil, err
		}
		keys = append(keys, v)
	}
	if err := keyRows.Err(); err != nil {
		keyRows.Close()
		return app, nil, nil, UsageSummary{}, nil, err
	}
	keyRows.Close()
	var usage UsageSummary
	err = s.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE status<>'succeeded'),coalesce(sum(input_tokens),0),coalesce(sum(output_tokens),0),coalesce(sum(duration_ms),0) FROM requests WHERE application_id=$1 AND started_at >= now()-interval '7 days'`, id).Scan(&usage.Requests, &usage.Failures, &usage.InputTokens, &usage.OutputTokens, &usage.DurationMS)
	if err != nil {
		return app, nil, nil, UsageSummary{}, nil, err
	}
	var last *time.Time
	_ = s.DB.QueryRow(ctx, `SELECT max(started_at) FROM requests WHERE application_id=$1`, id).Scan(&last)
	return app, accounts, keys, usage, last, nil
}
