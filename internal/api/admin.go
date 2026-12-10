package api

import (
	"crypto/sha256"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"net/http"
	"time"
)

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
