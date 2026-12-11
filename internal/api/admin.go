package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/accounts"
	"github.com/varaprasadreddy9676/ai-gateway/internal/apps"
	"github.com/varaprasadreddy9676/ai-gateway/internal/profiles"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"github.com/varaprasadreddy9676/ai-gateway/internal/usage"
)

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.ListAccounts(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, out)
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
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if in.MaxConcurrency == 0 {
		in.MaxConcurrency = 1
	}
	a, err := accounts.Create(r.Context(), s.Store, accounts.Input{ID: randomID(), Name: strings.TrimSpace(in.Name), Engine: in.Engine, AuthMethod: in.AuthMethod, Config: in.Config, Enabled: enabled, MaxConcurrency: in.MaxConcurrency, GroupName: in.GroupName})
	if errors.Is(err, accounts.ErrInvalid) {
		fail(w, r, 400, "invalid_account", "invalid account fields", nil)
		return
	}
	if err != nil {
		fail(w, r, 400, "invalid_account", "account could not be created", nil)
		return
	}
	if err := s.syncModelAccount(r.Context(), a.ID); err != nil {
		fail(w, r, 503, "model_sync_failed", "account was created but Bifrost could not be synchronized", nil)
		return
	}
	writeJSON(w, 201, a)
}
func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.ListApplications(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, out)
}

// applicationErrorMessage names a validation problem, or returns fallback for anything else.
func applicationErrorMessage(err error, fallback string) string {
	switch {
	case errors.Is(err, apps.ErrName):
		return "name is required"
	case errors.Is(err, apps.ErrPriority):
		return "priority must be between 1 and 4"
	case errors.Is(err, apps.ErrMaxInflight):
		return "max_inflight cannot be negative"
	case errors.Is(err, apps.ErrBudget):
		return "budget_usd cannot be negative"
	case errors.Is(err, apps.ErrBudgetAlert):
		return "budget_alert_pct must be between 1 and 100"
	case errors.Is(err, apps.ErrWorkspaceWrites):
		return "allow_workspace_writes requires allow_workspaces"
	}
	return fallback
}

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name                 string  `json:"name"`
		GroupName            string  `json:"group_name"`
		Disabled             bool    `json:"disabled"`
		AllowWorkspaces      bool    `json:"allow_workspaces"`
		AllowWorkspaceWrites bool    `json:"allow_workspace_writes"`
		MaxInflight          int     `json:"max_inflight"`
		Priority             int     `json:"priority"`
		BudgetUSD            float64 `json:"budget_usd"`
		BudgetAlertPct       int     `json:"budget_alert_pct"`
	}
	if !decode(w, r, &in) {
		return
	}
	a := store.Application{ID: randomID(), Name: in.Name, Disabled: in.Disabled, AllowWorkspaces: in.AllowWorkspaces, AllowWorkspaceWrites: in.AllowWorkspaceWrites, MaxInflight: in.MaxInflight, Priority: in.Priority, BudgetUSD: in.BudgetUSD, BudgetAlertPct: in.BudgetAlertPct}
	if in.GroupName != "" {
		a.GroupName = &in.GroupName
	}
	if err := apps.Create(r.Context(), s.Store, &a); err != nil {
		fail(w, r, 400, "invalid_application", applicationErrorMessage(err, "application could not be created"), nil)
		return
	}
	writeJSON(w, 201, a)
}
func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RateLimitPerMinute int `json:"rate_limit_per_minute"`
	}
	if r.Body != nil {
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
			fail(w, r, 400, "invalid_key", "rate_limit_per_minute must be an integer", nil)
			return
		}
	}
	k, err := apps.CreateKey(r.Context(), s.Store, chi.URLParam(r, "id"), in.RateLimitPerMinute)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	if errors.Is(err, apps.ErrRateLimit) {
		fail(w, r, 400, "invalid_key", "rate_limit_per_minute must be between 0 and 1000000", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 201, map[string]any{"id": k.ID, "key": k.Key, "prefix": k.Prefix, "rate_limit_per_minute": k.RateLimit})
}
func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	app := chi.URLParam(r, "id")
	exists, err := s.Store.ApplicationExists(r.Context(), app)
	if err != nil {
		internalError(w, r)
		return
	}
	if !exists {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	rows, err := s.Store.DB.Query(r.Context(), "SELECT id,prefix,rate_limit_per_minute FROM app_keys WHERE application_id=$1 AND revoked_at IS NULL ORDER BY id", app)
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	keys := []map[string]any{}
	for rows.Next() {
		var id, prefix string
		var limit int
		if err := rows.Scan(&id, &prefix, &limit); err != nil {
			internalError(w, r)
			return
		}
		keys = append(keys, map[string]any{"id": id, "prefix": prefix, "rate_limit_per_minute": limit})
	}
	if err := rows.Err(); err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, keys)
}
func (s *Server) updateKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RateLimitPerMinute *int `json:"rate_limit_per_minute"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.RateLimitPerMinute == nil || *in.RateLimitPerMinute < 0 || *in.RateLimitPerMinute > 1_000_000 {
		fail(w, r, 400, "invalid_key", "rate_limit_per_minute must be between 0 and 1000000", nil)
		return
	}
	ok, err := s.Store.SetAppKeyRateLimit(r.Context(), chi.URLParam(r, "id"), *in.RateLimitPerMinute)
	if err != nil {
		internalError(w, r)
		return
	}
	if !ok {
		fail(w, r, 404, "not_found", "active key not found", nil)
		return
	}
	writeJSON(w, 200, map[string]any{"id": chi.URLParam(r, "id"), "rate_limit_per_minute": *in.RateLimitPerMinute})
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	ok, err := s.Store.RevokeAppKey(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		internalError(w, r)
		return
	}
	if !ok {
		fail(w, r, 404, "not_found", "active key not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) allowAccounts(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if !decode(w, r, &raw) {
		return
	}
	var ids []string
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(raw, &ids); err != nil || ids == nil {
			fail(w, r, 400, "invalid_request", "expected an array of account IDs", nil)
			return
		}
	} else if strings.HasPrefix(trimmed, "{") {
		var wrapped struct {
			AccountIDs []string `json:"account_ids"`
		}
		dec := json.NewDecoder(strings.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&wrapped); err != nil || wrapped.AccountIDs == nil {
			fail(w, r, 400, "invalid_request", "expected an object with account_ids", nil)
			return
		}
		ids = wrapped.AccountIDs
	} else {
		fail(w, r, 400, "invalid_request", "expected an array or account_ids object", nil)
		return
	}
	app := chi.URLParam(r, "id")
	exists, err := s.Store.ApplicationExists(r.Context(), app)
	if err != nil {
		internalError(w, r)
		return
	}
	if !exists {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	if err = s.Store.SetApplicationAccounts(r.Context(), app, ids); err != nil {
		fail(w, r, 400, "invalid_accounts", "allowed accounts update failed", nil)
		return
	}
	writeJSON(w, 200, map[string][]string{"account_ids": ids})
}
func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := decodeProfile(w, r)
	if !ok {
		return
	}
	p.ID = randomID()
	if err := profiles.Save(r.Context(), s.Store, p, true); err != nil {
		profileError(w, r, err)
		return
	}
	writeJSON(w, 201, p)
}
func (s *Server) listProfiles(w http.ResponseWriter, r *http.Request) {
	out, err := s.Store.ListProfiles(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := decodeProfile(w, r)
	if !ok {
		return
	}
	p.ID = chi.URLParam(r, "id")
	// An omitted policy keeps the stored one, so an older client cannot silently widen the
	// agent's execution policy back to the defaults.
	if p.Policy == nil {
		var existing []byte
		if err := s.Store.DB.QueryRow(r.Context(), `SELECT policy FROM profiles WHERE id=$1`, p.ID).Scan(&existing); err == nil {
			p.Policy = existing
		}
	}
	if err := profiles.Save(r.Context(), s.Store, p, false); err != nil {
		profileError(w, r, err)
		return
	}
	writeJSON(w, 200, p)
}
func decodeProfile(w http.ResponseWriter, r *http.Request) (store.Profile, bool) {
	var in struct {
		Name       string          `json:"name"`
		Kind       string          `json:"kind"`
		Capability string          `json:"capability"`
		Defaults   json.RawMessage `json:"defaults"`
		Policy     json.RawMessage `json:"policy"`
		Timeout    int             `json:"timeout_s"`
		Targets    []store.Target  `json:"targets"`
	}
	if !decode(w, r, &in) {
		return store.Profile{}, false
	}
	if in.Timeout == 0 {
		in.Timeout = 600
	}
	if len(in.Defaults) == 0 {
		in.Defaults = json.RawMessage(`{}`)
	}

	if in.Capability != "" && (len(in.Capability) > 80 || strings.TrimSpace(in.Capability) != in.Capability) {
		fail(w, r, 400, "invalid_profile", "invalid capability", nil)
		return store.Profile{}, false
	}
	return store.Profile{Name: strings.TrimSpace(in.Name), Kind: in.Kind, Capability: optionalString(in.Capability), Defaults: in.Defaults, Policy: in.Policy, TimeoutS: in.Timeout, Targets: in.Targets}, true
}
func profileError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, profiles.ErrInvalid) {
		msg := "invalid profile fields or targets"
		if reason := profiles.Reason(err); reason != "" {
			msg = reason
		}
		fail(w, r, 400, "invalid_profile", msg, nil)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		fail(w, r, 404, "not_found", "profile not found", nil)
		return
	}
	fail(w, r, 400, "invalid_profile", "profile could not be saved", nil)
}
func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	out, err := usage.Summary(r.Context(), s.Store, usageFilter(r))
	if err != nil {
		fail(w, r, 400, "invalid_filter", "usage filters are invalid", nil)
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) listRequests(w http.ResponseWriter, r *http.Request) {
	limit, offset := 100, 0
	var err error
	if v := r.URL.Query().Get("limit"); v != "" {
		limit, err = strconv.Atoi(v)
		if err != nil || limit < 1 || limit > 1000 {
			fail(w, r, 400, "invalid_filter", "limit must be between 1 and 1000", nil)
			return
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		offset, err = strconv.Atoi(v)
		if err != nil || offset < 0 {
			fail(w, r, 400, "invalid_filter", "offset must be non-negative", nil)
			return
		}
	}
	out, err := usage.Requests(r.Context(), s.Store, usageFilter(r), limit, offset)
	if err != nil {
		fail(w, r, 400, "invalid_filter", "request filters are invalid", nil)
		return
	}
	writeJSON(w, 200, map[string]any{"data": out, "limit": limit, "offset": offset})
}
func usageFilter(r *http.Request) store.UsageFilter {
	q := r.URL.Query()
	return store.UsageFilter{Application: q.Get("application"), Account: q.Get("account"), Engine: q.Get("engine"), Profile: q.Get("profile"), From: q.Get("from"), To: q.Get("to")}
}
func optionalString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
func internalError(w http.ResponseWriter, r *http.Request) {
	fail(w, r, 500, "internal", "internal server error", nil)
}
