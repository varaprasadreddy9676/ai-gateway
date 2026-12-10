package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/accounts"
	"github.com/varaprasadreddy9676/ai-gateway/internal/apps"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

func (s *Server) getApplicationAccounts(w http.ResponseWriter, r *http.Request) {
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
	rows, err := s.Store.DB.Query(r.Context(), "SELECT account_id FROM application_accounts WHERE application_id=$1 ORDER BY account_id", app)
	if err != nil {
		internalError(w, r)
		return
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			internalError(w, r)
			return
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"account_ids": ids})
}

type accountRequest struct {
	Name           string         `json:"name"`
	Engine         string         `json:"engine"`
	AuthMethod     string         `json:"auth_method"`
	Config         map[string]any `json:"config"`
	Enabled        *bool          `json:"enabled"`
	MaxConcurrency int            `json:"max_concurrency"`
	GroupName      string         `json:"group_name"`
}

func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request) {
	var in accountRequest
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
	input := accounts.Input{ID: chi.URLParam(r, "id"), Name: strings.TrimSpace(in.Name), Engine: in.Engine, AuthMethod: in.AuthMethod, Config: in.Config, Enabled: enabled, MaxConcurrency: in.MaxConcurrency, GroupName: in.GroupName}
	var previousEngine string
	_ = s.Store.DB.QueryRow(r.Context(), `SELECT engine FROM accounts WHERE id=$1`, input.ID).Scan(&previousEngine)
	a, err := accounts.Validate(input)
	if err != nil {
		fail(w, r, 400, "invalid_account", "invalid account fields", nil)
		return
	}
	ok, err := s.Store.UpdateAccount(r.Context(), a)
	if err != nil {
		fail(w, r, 409, "account_update_conflict", "account could not be updated", nil)
		return
	}
	if !ok {
		fail(w, r, 404, "not_found", "account not found", nil)
		return
	}
	if isModelEngine(previousEngine) && !isModelEngine(a.Engine) && s.ModelGW != nil {
		if err := s.ModelGW.Delete(r.Context(), a.ID); err != nil {
			fail(w, r, 503, "model_sync_failed", "account was updated but Bifrost could not be synchronized", nil)
			return
		}
	} else if err := s.syncModelAccount(r.Context(), a.ID); err != nil {
		fail(w, r, 503, "model_sync_failed", "account was updated but Bifrost could not be synchronized", nil)
		return
	}
	writeJSON(w, 200, a)
}
func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.deleteModelAccount(r.Context(), id); err != nil {
		fail(w, r, 503, "model_sync_failed", "Bifrost could not remove the account provider", nil)
		return
	}
	ok, err := s.Store.DeleteAccount(r.Context(), id)
	if err != nil {
		fail(w, r, 409, "account_in_use", "account is referenced and cannot be deleted", nil)
		return
	}
	if !ok {
		fail(w, r, 404, "not_found", "account not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) updateApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name                 string   `json:"name"`
		GroupName            string   `json:"group_name"`
		Disabled             bool     `json:"disabled"`
		AllowWorkspaces      *bool    `json:"allow_workspaces"`
		AllowWorkspaceWrites *bool    `json:"allow_workspace_writes"`
		MaxInflight          *int     `json:"max_inflight"`
		Priority             *int     `json:"priority"`
		BudgetUSD            *float64 `json:"budget_usd"`
		BudgetAlertPct       *int     `json:"budget_alert_pct"`
	}
	if !decode(w, r, &in) {
		return
	}
	a := store.Application{ID: chi.URLParam(r, "id"), Name: in.Name, Disabled: in.Disabled}
	if in.GroupName != "" {
		a.GroupName = &in.GroupName
	}
	// Omitted admission fields keep their stored value, so a client that only renames an
	// application (such as an older console) cannot silently reset its limits.
	if in.MaxInflight == nil || in.Priority == nil || in.AllowWorkspaces == nil || in.AllowWorkspaceWrites == nil || in.BudgetUSD == nil || in.BudgetAlertPct == nil {
		var maxInflight, priority, alertPct int
		var budget float64
		var allowWorkspaces, allowWorkspaceWrites bool
		if err := s.Store.DB.QueryRow(r.Context(), `SELECT max_inflight, priority, allow_workspaces, allow_workspace_writes, budget_usd, budget_alert_pct FROM applications WHERE id=$1`, a.ID).
			Scan(&maxInflight, &priority, &allowWorkspaces, &allowWorkspaceWrites, &budget, &alertPct); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				fail(w, r, 404, "not_found", "application not found", nil)
				return
			}
			internalError(w, r)
			return
		}
		if in.MaxInflight == nil {
			a.MaxInflight = maxInflight
		}
		if in.Priority == nil {
			a.Priority = priority
		}
		if in.AllowWorkspaces == nil {
			a.AllowWorkspaces = allowWorkspaces
		}
		if in.AllowWorkspaceWrites == nil {
			a.AllowWorkspaceWrites = allowWorkspaceWrites
		}
		if in.BudgetUSD == nil {
			a.BudgetUSD = budget
		}
		if in.BudgetAlertPct == nil {
			a.BudgetAlertPct = alertPct
		}
	}
	if in.MaxInflight != nil {
		a.MaxInflight = *in.MaxInflight
	}
	if in.Priority != nil {
		a.Priority = *in.Priority
	}
	if in.AllowWorkspaces != nil {
		a.AllowWorkspaces = *in.AllowWorkspaces
	}
	if in.AllowWorkspaceWrites != nil {
		a.AllowWorkspaceWrites = *in.AllowWorkspaceWrites
	}
	if in.BudgetUSD != nil {
		a.BudgetUSD = *in.BudgetUSD
	}
	if in.BudgetAlertPct != nil {
		a.BudgetAlertPct = *in.BudgetAlertPct
	}
	ok, err := apps.Update(r.Context(), s.Store, &a)
	if err != nil {
		if msg := applicationErrorMessage(err, ""); msg != "" {
			fail(w, r, 400, "invalid_application", msg, nil)
			return
		}
		fail(w, r, 409, "application_update_conflict", "application could not be updated", nil)
		return
	}
	if !ok {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	writeJSON(w, 200, a)
}
func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) {
	ok, err := s.Store.DeleteApplication(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		fail(w, r, 409, "application_in_use", "application is referenced and cannot be deleted", nil)
		return
	}
	if !ok {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	ok, err := s.Store.DeleteProfile(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		internalError(w, r)
		return
	}
	if !ok {
		fail(w, r, 404, "not_found", "profile not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
