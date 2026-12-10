package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

type Server struct {
	Store      *store.Store
	AdminToken string
}
type envelope struct {
	Error apiError `json:"error"`
}
type apiError struct {
	Type      string `json:"type"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	Details   any    `json:"details,omitempty"`
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(requestID)
	r.Route("/admin/v1", func(r chi.Router) {
		r.Use(s.admin)
		r.Get("/accounts", s.listAccounts)
		r.Post("/accounts", s.createAccount)
		r.Get("/applications", s.listApps)
		r.Post("/applications", s.createApp)
		r.Post("/applications/{id}/keys", s.createKey)
		r.Delete("/keys/{id}", s.revokeKey)
		r.Put("/applications/{id}/accounts", s.allowAccounts)
		r.Post("/profiles", s.createProfile)
		r.Put("/profiles/{id}", s.updateProfile)
		r.Get("/usage", s.usage)
	})
	r.Route("/v1", func(r chi.Router) {
		r.Use(s.appAuth)
		r.Post("/tasks", s.submitTask)
		r.Get("/tasks/{id}", s.getTask)
		r.Get("/tasks/{id}/events", s.events)
		r.Delete("/tasks/{id}", s.cancelTask)
		r.Post("/chat/completions", s.chat)
		r.Get("/models", s.models)
	})
	return r
}
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := randomID()
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, contextWithID(r, id))
	})
}

// context key is intentionally private to this package.
type requestIDKey struct{}

func contextWithID(r *http.Request, id string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id))
}
func fail(w http.ResponseWriter, r *http.Request, status int, typ, msg string, details any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(envelope{apiError{typ, msg, requestIDFrom(r), details}})
}
func requestIDFrom(r *http.Request) string {
	v, _ := r.Context().Value(requestIDKey{}).(string)
	return v
}
func (s *Server) admin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, e := os.ReadFile(s.AdminToken)
		if e != nil || strings.TrimSpace(string(b)) == "" || r.Header.Get("Authorization") != "Bearer "+strings.TrimSpace(string(b)) {
			fail(w, r, 401, "unauthorized", "admin token required", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type appContextKey struct{}

func (s *Server) appAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !strings.HasPrefix(raw, "gwk_") {
			fail(w, r, 401, "unauthorized", "application key required", nil)
			return
		}
		sum := sha256.Sum256([]byte(raw))
		var app string
		e := s.Store.DB.QueryRow(r.Context(), `SELECT k.application_id FROM app_keys k JOIN applications a ON a.id=k.application_id WHERE k.key_hash=$1 AND k.revoked_at IS NULL AND NOT a.disabled`, sum[:]).Scan(&app)
		if e != nil {
			fail(w, r, 401, "unauthorized", "invalid application key", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), appContextKey{}, app)))
	})
}
func appID(r *http.Request) string { v, _ := r.Context().Value(appContextKey{}).(string); return v }
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		fail(w, r, 400, "invalid_request", "invalid JSON request", e.Error())
		return false
	}
	return true
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func randomID() string { var b [16]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	rows, e := s.Store.DB.Query(r.Context(), "SELECT id,name,engine,auth_method,config,state_volume,enabled,max_concurrency,health,health_detail,cooldown_until,group_name,created_at FROM accounts ORDER BY created_at")
	if e != nil {
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, engine, auth, volume, health string
		var config []byte
		var enabled bool
		var max int
		var detail, group *string
		var cooldown *time.Time
		var created time.Time
		if rows.Scan(&id, &name, &engine, &auth, &config, &volume, &enabled, &max, &health, &detail, &cooldown, &group, &created) == nil {
			out = append(out, map[string]any{"id": id, "name": name, "engine": engine, "auth_method": auth, "config": json.RawMessage(config), "state_volume": volume, "enabled": enabled, "max_concurrency": max, "health": health, "health_detail": detail, "cooldown_until": cooldown, "group_name": group, "created_at": created})
		}
	}
	writeJSON(w, 200, out)
}
func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name           string         `json:"name"`
		Engine         string         `json:"engine"`
		AuthMethod     string         `json:"auth_method"`
		Config         map[string]any `json:"config"`
		Enabled        *bool          `json:"enabled"`
		MaxConcurrency int            `json:"max_concurrency"`
		GroupName      string         `json:"group_name"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Name == "" || !oneOf(in.Engine, "codex", "claude_code", "agy") || !oneOf(in.AuthMethod, "subscription", "api_key") {
		fail(w, r, 400, "invalid_account", "invalid account fields", nil)
		return
	}
	id := randomID()
	cfg, _ := json.Marshal(in.Config)
	enabled := in.Enabled == nil || *in.Enabled
	if in.MaxConcurrency < 1 {
		in.MaxConcurrency = 1
	}
	_, e := s.Store.DB.Exec(r.Context(), `INSERT INTO accounts(id,name,engine,auth_method,config,state_volume,enabled,max_concurrency,group_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''))`, id, in.Name, in.Engine, in.AuthMethod, cfg, "gw-acct-"+id, enabled, in.MaxConcurrency, in.GroupName)
	if e != nil {
		fail(w, r, 400, "invalid_account", "account could not be created", e.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"id": id, "name": in.Name, "engine": in.Engine, "auth_method": in.AuthMethod, "config": in.Config, "state_volume": "gw-acct-" + id, "enabled": enabled, "max_concurrency": in.MaxConcurrency, "health": "unknown"})
}
func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	rows, e := s.Store.DB.Query(r.Context(), "SELECT id,name,group_name,disabled FROM applications ORDER BY name")
	if e != nil {
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name string
		var group *string
		var disabled bool
		if rows.Scan(&id, &name, &group, &disabled) == nil {
			out = append(out, map[string]any{"id": id, "name": name, "group_name": group, "disabled": disabled})
		}
	}
	writeJSON(w, 200, out)
}
func (s *Server) createApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name      string `json:"name"`
		GroupName string `json:"group_name"`
		Disabled  bool   `json:"disabled"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Name == "" {
		fail(w, r, 400, "invalid_application", "name is required", nil)
		return
	}
	id := randomID()
	_, e := s.Store.DB.Exec(r.Context(), "INSERT INTO applications(id,name,group_name,disabled) VALUES($1,$2,NULLIF($3,''),$4)", id, in.Name, in.GroupName, in.Disabled)
	if e != nil {
		fail(w, r, 400, "invalid_application", "application could not be created", nil)
		return
	}
	writeJSON(w, 201, map[string]any{"id": id, "name": in.Name, "group_name": in.GroupName, "disabled": in.Disabled})
}
func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	app := chi.URLParam(r, "id")
	if !exists(r.Context(), s.Store, `SELECT EXISTS(SELECT 1 FROM applications WHERE id=$1)`, app) {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	key := "gwk_" + randomSecret()
	sum := sha256.Sum256([]byte(key))
	id := randomID()
	_, e := s.Store.DB.Exec(r.Context(), "INSERT INTO app_keys(id,application_id,prefix,key_hash) VALUES($1,$2,$3,$4)", id, app, key[:12], sum[:])
	if e != nil {
		fail(w, r, 500, "internal", "key creation failed", nil)
		return
	}
	writeJSON(w, 201, map[string]any{"id": id, "key": key, "prefix": key[:12]})
}
func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	tag, e := s.Store.DB.Exec(r.Context(), "UPDATE app_keys SET revoked_at=now() WHERE id=$1 AND revoked_at IS NULL", chi.URLParam(r, "id"))
	if e != nil || tag.RowsAffected() == 0 {
		fail(w, r, 404, "not_found", "active key not found", nil)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) allowAccounts(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if !decode(w, r, &ids) {
		return
	}
	app := chi.URLParam(r, "id")
	tx, e := s.Store.DB.Begin(r.Context())
	if e != nil {
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	defer tx.Rollback(r.Context())
	if _, e = tx.Exec(r.Context(), "DELETE FROM application_accounts WHERE application_id=$1", app); e == nil {
		for _, id := range ids {
			if _, e = tx.Exec(r.Context(), "INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)", app, id); e != nil {
				break
			}
		}
	}
	if e != nil {
		fail(w, r, 400, "invalid_accounts", "allowed accounts update failed", nil)
		return
	}
	if e = tx.Commit(r.Context()); e != nil {
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	writeJSON(w, 200, map[string]any{"account_ids": ids})
}
func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	var in profileInput
	if !decode(w, r, &in) {
		return
	}
	s.saveProfile(w, r, "", in, true)
}
func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	var in profileInput
	if !decode(w, r, &in) {
		return
	}
	s.saveProfile(w, r, chi.URLParam(r, "id"), in, false)
}

type target struct {
	Engine    string  `json:"engine"`
	Model     string  `json:"model"`
	AccountID *string `json:"account_id"`
}
type profileInput struct {
	Name       string         `json:"name"`
	Kind       string         `json:"kind"`
	Capability string         `json:"capability"`
	Defaults   map[string]any `json:"defaults"`
	Timeout    int            `json:"timeout_s"`
	Targets    []target       `json:"targets"`
}

func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request, id string, in profileInput, create bool) {
	if in.Name == "" || !oneOf(in.Kind, "agent", "model") || len(in.Targets) == 0 {
		fail(w, r, 400, "invalid_profile", "name, kind and targets are required", nil)
		return
	}
	for _, t := range in.Targets {
		if !oneOf(t.Engine, "codex", "claude_code", "agy") || t.Model == "" {
			fail(w, r, 400, "invalid_profile", "invalid profile target", nil)
			return
		}
	}
	if in.Timeout < 1 {
		in.Timeout = 600
	}
	if in.Defaults == nil {
		in.Defaults = map[string]any{}
	}
	raw, _ := json.Marshal(in.Defaults)
	tx, e := s.Store.DB.Begin(r.Context())
	if e != nil {
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	defer tx.Rollback(r.Context())
	if create {
		id = randomID()
		_, e = tx.Exec(r.Context(), "INSERT INTO profiles(id,name,kind,capability,defaults,timeout_s) VALUES($1,$2,$3,NULLIF($4,''),$5,$6)", id, in.Name, in.Kind, in.Capability, raw, in.Timeout)
	} else {
		_, e = tx.Exec(r.Context(), "UPDATE profiles SET name=$2,kind=$3,capability=NULLIF($4,''),defaults=$5,timeout_s=$6 WHERE id=$1", id, in.Name, in.Kind, in.Capability, raw, in.Timeout)
		if e == nil {
			_, e = tx.Exec(r.Context(), "DELETE FROM profile_targets WHERE profile_id=$1", id)
		}
	}
	for i, t := range in.Targets {
		if e != nil {
			break
		}
		_, e = tx.Exec(r.Context(), "INSERT INTO profile_targets(profile_id,position,engine,model,account_id) VALUES($1,$2,$3,$4,$5)", id, i, t.Engine, t.Model, t.AccountID)
	}
	if e != nil {
		fail(w, r, 400, "invalid_profile", "profile save failed", e.Error())
		return
	}
	if e = tx.Commit(r.Context()); e != nil {
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	writeJSON(w, 200, map[string]any{"id": id, "name": in.Name, "kind": in.Kind, "timeout_s": in.Timeout, "targets": in.Targets})
}
func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	rows, e := s.Store.DB.Query(r.Context(), `SELECT count(*),coalesce(sum(duration_ms),0),count(*) FILTER(WHERE status='succeeded'),count(*) FILTER(WHERE status<>'succeeded'),coalesce(sum(input_tokens),0),coalesce(sum(output_tokens),0) FROM requests WHERE ($1='' OR application_id=$1) AND ($2='' OR account_id=$2) AND ($3='' OR engine=$3) AND ($4='' OR started_at >= $4::timestamptz) AND ($5='' OR started_at < $5::timestamptz)`, r.URL.Query().Get("application"), r.URL.Query().Get("account"), r.URL.Query().Get("engine"), r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if e != nil {
		fail(w, r, 500, "internal", "usage query failed", nil)
		return
	}
	defer rows.Close()
	if rows.Next() {
		var count, duration, ok, failed, in, out int64
		_ = rows.Scan(&count, &duration, &ok, &failed, &in, &out)
		writeJSON(w, 200, map[string]any{"requests": count, "duration_ms": duration, "succeeded": ok, "failed": failed, "input_tokens": in, "output_tokens": out})
		return
	}
	writeJSON(w, 200, map[string]any{})
}
func (s *Server) submitTask(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Profile string `json:"profile"`
		Input   struct {
			Instructions string `json:"instructions"`
			Files        []struct {
				Name string `json:"name"`
				Text string `json:"text"`
			} `json:"files"`
		} `json:"input"`
		OutputSchema json.RawMessage `json:"output_schema"`
		SessionID    string          `json:"session_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Profile == "" || strings.TrimSpace(in.Input.Instructions) == "" {
		fail(w, r, 400, "invalid_task", "profile and input.instructions are required", nil)
		return
	}
	total := 0
	for _, f := range in.Input.Files {
		total += len(f.Text)
		if f.Name == "" {
			fail(w, r, 400, "invalid_task", "file name is required", nil)
			return
		}
	}
	if total > 1<<20 {
		fail(w, r, 413, "files_too_large", "inline files exceed 1 MB", nil)
		return
	}
	wait := 0
	if v := r.URL.Query().Get("wait"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n < 0 || n > 120 {
			fail(w, r, 400, "invalid_wait", "wait must be between 0 and 120 seconds", nil)
			return
		}
		wait = n
	}
	_ = wait
	var profileID string
	if e := s.Store.DB.QueryRow(r.Context(), "SELECT id FROM profiles WHERE name=$1", in.Profile).Scan(&profileID); e != nil {
		fail(w, r, 400, "invalid_profile", "unknown profile", nil)
		return
	}
	body, _ := json.Marshal(in)
	hash := sha256.Sum256(body)
	id := randomID()
	idem := r.Header.Get("Idempotency-Key")
	app := appID(r)
	tx, e := s.Store.DB.Begin(r.Context())
	if e != nil {
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	defer tx.Rollback(r.Context())
	if idem != "" {
		var oldID string
		var oldHash []byte
		e = tx.QueryRow(r.Context(), "SELECT id,body_hash FROM tasks WHERE application_id=$1 AND idempotency_key=$2", app, idem).Scan(&oldID, &oldHash)
		if e == nil {
			if subtle.ConstantTimeCompare(oldHash, hash[:]) != 1 {
				fail(w, r, 409, "idempotency_conflict", "key was used with a different request", nil)
				return
			}
			_ = tx.Commit(r.Context())
			s.getTaskID(w, r, oldID, 200)
			return
		}
	}
	_, e = tx.Exec(r.Context(), `INSERT INTO tasks(id,application_id,profile,session_id,status,input,output_schema,idempotency_key,body_hash) VALUES($1,$2,$3,NULLIF($4,''),'queued',$5,$6,NULLIF($7,''),$8) ON CONFLICT(application_id,idempotency_key) DO NOTHING`, id, app, in.Profile, in.SessionID, mustJSON(in.Input), nullableJSON(in.OutputSchema), idem, hash[:])
	if e != nil {
		fail(w, r, 500, "internal", "task could not be created", nil)
		return
	}
	if idem != "" {
		var actual string
		if e = tx.QueryRow(r.Context(), "SELECT id FROM tasks WHERE application_id=$1 AND idempotency_key=$2", app, idem).Scan(&actual); e != nil {
			fail(w, r, 500, "internal", "task lookup failed", nil)
			return
		}
		if actual != id {
			var oldHash []byte
			_ = tx.QueryRow(r.Context(), "SELECT body_hash FROM tasks WHERE id=$1", actual).Scan(&oldHash)
			if subtle.ConstantTimeCompare(oldHash, hash[:]) != 1 {
				fail(w, r, 409, "idempotency_conflict", "key was used with a different request", nil)
				return
			}
			_ = tx.Commit(r.Context())
			s.getTaskID(w, r, actual, 200)
			return
		}
	}
	if _, e = tx.Exec(r.Context(), "INSERT INTO task_events(task_id,type,data) VALUES($1,'queued','{}')", id); e != nil {
		fail(w, r, 500, "internal", "task event could not be created", nil)
		return
	}
	if e = tx.Commit(r.Context()); e != nil {
		fail(w, r, 500, "internal", "task could not be committed", nil)
		return
	}
	s.getTaskID(w, r, id, 202)
}
func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	s.getTaskID(w, r, chi.URLParam(r, "id"), 200)
}
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	var owned bool
	if s.Store.DB.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND application_id=$2)", chi.URLParam(r, "id"), appID(r)).Scan(&owned) != nil || !owned {
		fail(w, r, 404, "not_found", "task not found", nil)
		return
	}
	last, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, r, 500, "stream_unsupported", "streaming unsupported", nil)
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		rows, e := s.Store.DB.Query(r.Context(), "SELECT id,type,data FROM task_events WHERE task_id=$1 AND id>$2 ORDER BY id", chi.URLParam(r, "id"), last)
		if e != nil {
			return
		}
		for rows.Next() {
			var id int64
			var typ string
			var data []byte
			if rows.Scan(&id, &typ, &data) == nil {
				_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", id, typ, data)
				last = id
			}
		}
		rows.Close()
		flusher.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	tag, e := s.Store.DB.Exec(r.Context(), `UPDATE tasks SET status='canceled',finished_at=now() WHERE id=$1 AND application_id=$2 AND status IN ('queued','running')`, chi.URLParam(r, "id"), appID(r))
	if e != nil || tag.RowsAffected() == 0 {
		fail(w, r, 404, "not_found", "active task not found", nil)
		return
	}
	_, _ = s.Store.DB.Exec(r.Context(), "INSERT INTO task_events(task_id,type,data) VALUES($1,'canceled','{}')", chi.URLParam(r, "id"))
	s.getTaskID(w, r, chi.URLParam(r, "id"), 200)
}
func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	fail(w, r, 501, "not_implemented", "chat execution not configured", nil)
}
func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	rows, e := s.Store.DB.Query(r.Context(), "SELECT name FROM profiles ORDER BY name")
	if e != nil {
		fail(w, r, 500, "internal", "database error", nil)
		return
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, map[string]string{"id": n, "object": "model", "owned_by": "ai-gateway"})
		}
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": out})
}

func (s *Server) getTaskID(w http.ResponseWriter, r *http.Request, id string, status int) {
	var profile, state string
	var input, result, errData []byte
	var created time.Time
	e := s.Store.DB.QueryRow(r.Context(), `SELECT profile,status,input,result,error,created_at FROM tasks WHERE id=$1 AND application_id=$2`, id, appID(r)).Scan(&profile, &state, &input, &result, &errData, &created)
	if e != nil {
		fail(w, r, 404, "not_found", "task not found", nil)
		return
	}
	out := map[string]any{"id": id, "profile": profile, "status": state, "input": json.RawMessage(input), "created_at": created}
	if len(result) > 0 {
		out["result"] = json.RawMessage(result)
	}
	if len(errData) > 0 {
		out["error"] = json.RawMessage(errData)
	}
	writeJSON(w, status, out)
}
func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }
func nullableJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}
func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}
func randomSecret() string { var b [32]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func exists(ctx context.Context, s *store.Store, q string, args ...any) bool {
	var ok bool
	return s.DB.QueryRow(ctx, q, args...).Scan(&ok) == nil && ok
}
