package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/accounts"
	"github.com/varaprasadreddy9676/ai-gateway/internal/apps"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
)

func (s *Server) getApplicationAccounts(w http.ResponseWriter, r *http.Request) {
	app := chi.URLParam(r, "id")
	if !checkAppAccess(w, r, app) {
		return
	}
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
	var notFound bool
	err = s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		_, beforeSnap := s.loadAccountSnapshot(txCtx, a.ID)
		ok, err := s.Store.UpdateAccount(txCtx, a)
		if err != nil {
			return err
		}
		if !ok {
			notFound = true
			return nil
		}
		_, afterSnap := s.loadAccountSnapshot(txCtx, a.ID)
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "account.update",
			ResourceType: "account",
			ResourceID:   a.ID,
			Summary:      "Updated account " + a.Name,
			Before:       beforeSnap,
			After:        afterSnap,
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		fail(w, r, 409, "account_update_conflict", "account could not be updated", nil)
		return
	}
	if notFound {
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
	var notFound bool
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		acct, beforeSnap := s.loadAccountSnapshot(txCtx, id)
		ok, err := s.Store.DeleteAccount(txCtx, id)
		if err != nil {
			return err
		}
		if !ok {
			notFound = true
			return nil
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "account.delete",
			ResourceType: "account",
			ResourceID:   id,
			Summary:      "Deleted account " + acct.Name,
			Before:       beforeSnap,
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		fail(w, r, 409, "account_in_use", "account is referenced and cannot be deleted", nil)
		return
	}
	if notFound {
		fail(w, r, 404, "not_found", "account not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) updateApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name                    string   `json:"name"`
		GroupName               string   `json:"group_name"`
		Disabled                bool     `json:"disabled"`
		AllowWorkspaces         *bool    `json:"allow_workspaces"`
		AllowWorkspaceWrites    *bool    `json:"allow_workspace_writes"`
		MaxInflight             *int     `json:"max_inflight"`
		Priority                *int     `json:"priority"`
		BudgetUSD               *float64 `json:"budget_usd"`
		BudgetAlertPct          *int     `json:"budget_alert_pct"`
		BudgetBasis             *string  `json:"budget_basis"`
		WorkspaceAccessMode     *string  `json:"workspace_access_mode"`
		WorkspaceRunnerUID      *int     `json:"workspace_runner_uid"`
		WorkspaceRunnerGID      *int     `json:"workspace_runner_gid"`
		PayloadRetentionSeconds *int     `json:"payload_retention_seconds"`
		ResponseCacheTTLSeconds *int     `json:"response_cache_ttl_seconds"`
		ExecutionModes          *string  `json:"execution_modes"`
	}
	if !decode(w, r, &in) {
		return
	}
	a := store.Application{ID: chi.URLParam(r, "id"), Name: in.Name, Disabled: in.Disabled}
	if in.GroupName != "" {
		a.GroupName = &in.GroupName
	}
	var maxInflight, priority, alertPct, wsUID, wsGID int
	var budget float64
	var budgetBasis, wsMode string
	var allowWorkspaces, allowWorkspaceWrites bool
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT max_inflight, priority, allow_workspaces, allow_workspace_writes, budget_usd, budget_alert_pct, budget_basis, workspace_access_mode, workspace_runner_uid, workspace_runner_gid FROM applications WHERE id=$1`, a.ID).
		Scan(&maxInflight, &priority, &allowWorkspaces, &allowWorkspaceWrites, &budget, &alertPct, &budgetBasis, &wsMode, &wsUID, &wsGID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, r, 404, "not_found", "application not found", nil)
			return
		}
		internalError(w, r)
		return
	}
	if !isAdminRole(r) {
		if (in.BudgetUSD != nil && *in.BudgetUSD != budget) || (in.BudgetAlertPct != nil && *in.BudgetAlertPct != alertPct) || (in.BudgetBasis != nil && *in.BudgetBasis != budgetBasis) {
			fail(w, r, 403, "forbidden", "admin role required to modify budgets", nil)
			return
		}
	}
	// Omitted admission fields keep their stored value, so a client that only renames an
	// application (such as an older console) cannot silently reset its limits.
	if in.MaxInflight == nil {
		a.MaxInflight = maxInflight
	} else {
		a.MaxInflight = *in.MaxInflight
	}
	if in.Priority == nil {
		a.Priority = priority
	} else {
		a.Priority = *in.Priority
	}
	if in.AllowWorkspaces == nil {
		a.AllowWorkspaces = allowWorkspaces
	} else {
		a.AllowWorkspaces = *in.AllowWorkspaces
	}
	if in.AllowWorkspaceWrites == nil {
		a.AllowWorkspaceWrites = allowWorkspaceWrites
	} else {
		a.AllowWorkspaceWrites = *in.AllowWorkspaceWrites
	}
	if in.BudgetUSD == nil {
		a.BudgetUSD = budget
	} else {
		a.BudgetUSD = *in.BudgetUSD
	}
	if in.BudgetAlertPct == nil {
		a.BudgetAlertPct = alertPct
	} else {
		a.BudgetAlertPct = *in.BudgetAlertPct
	}
	if in.BudgetBasis == nil {
		a.BudgetBasis = budgetBasis
	} else {
		a.BudgetBasis = *in.BudgetBasis
	}
	if in.WorkspaceAccessMode == nil {
		a.WorkspaceAccessMode = wsMode
	} else {
		a.WorkspaceAccessMode = *in.WorkspaceAccessMode
	}
	if in.WorkspaceRunnerUID == nil {
		a.WorkspaceRunnerUID = wsUID
	} else {
		a.WorkspaceRunnerUID = *in.WorkspaceRunnerUID
	}
	if in.WorkspaceRunnerGID == nil {
		a.WorkspaceRunnerGID = wsGID
	} else {
		a.WorkspaceRunnerGID = *in.WorkspaceRunnerGID
	}
	if in.ExecutionModes != nil {
		if !isAdminRole(r) {
			fail(w, r, 403, "forbidden", "admin role required to change execution modes", nil)
			return
		}
		if m := *in.ExecutionModes; m != "any" && m != "model_only" && m != "agent_only" {
			fail(w, r, 400, "invalid_application", "execution_modes must be any, model_only or agent_only", nil)
			return
		}
	}
	if in.PayloadRetentionSeconds != nil {
		if !isAdminRole(r) {
			fail(w, r, 403, "forbidden", "admin role required to change retention", nil)
			return
		}
		ceiling := int(tasks.PayloadCeiling() / time.Second)
		if *in.PayloadRetentionSeconds < -1 || (ceiling > 0 && *in.PayloadRetentionSeconds > ceiling) {
			fail(w, r, 400, "invalid_application", fmt.Sprintf("payload_retention_seconds must be -1 (inherit) or between 0 and the operator ceiling of %d seconds", ceiling), nil)
			return
		}
	}
	if in.ResponseCacheTTLSeconds != nil {
		if !isAdminRole(r) {
			fail(w, r, 403, "forbidden", "admin role required to change response caching", nil)
			return
		}
		if *in.ResponseCacheTTLSeconds < 0 || *in.ResponseCacheTTLSeconds > cacheMaxTTL() {
			fail(w, r, 400, "invalid_application", fmt.Sprintf("response_cache_ttl_seconds must be 0 (off) to %d", cacheMaxTTL()), nil)
			return
		}
	}
	var prevApp store.Application
	var notFound bool
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		var beforeSnap json.RawMessage
		prevApp, beforeSnap = s.loadApplicationSnapshot(txCtx, a.ID)
		ok, err := apps.Update(txCtx, s.Store, &a)
		if err != nil {
			return err
		}
		if !ok {
			notFound = true
			return nil
		}
		if in.ExecutionModes != nil {
			if _, err := s.Store.Conn(txCtx).Exec(txCtx, `UPDATE applications SET execution_modes=$2 WHERE id=$1`, a.ID, *in.ExecutionModes); err != nil {
				return err
			}
			if err := s.writeAuditTx(txCtx, r, audit.Entry{Action: "application.execution_modes_update", ResourceType: "application", ResourceID: a.ID, AppID: a.ID,
				Summary: "Changed execution modes for application " + a.Name, After: mustJSON(map[string]any{"execution_modes": *in.ExecutionModes})}); err != nil {
				return err
			}
		}
		if in.ResponseCacheTTLSeconds != nil {
			if _, err := s.Store.Conn(txCtx).Exec(txCtx, `UPDATE applications SET response_cache_ttl_seconds=$2 WHERE id=$1`, a.ID, *in.ResponseCacheTTLSeconds); err != nil {
				return err
			}
			if *in.ResponseCacheTTLSeconds == 0 {
				_, _ = s.Store.Conn(txCtx).Exec(txCtx, `DELETE FROM response_cache WHERE application_id=$1`, a.ID)
			}
			if err := s.writeAuditTx(txCtx, r, audit.Entry{Action: "application.response_cache_update", ResourceType: "application", ResourceID: a.ID, AppID: a.ID,
				Summary: "Changed response caching for application " + a.Name, After: mustJSON(map[string]any{"response_cache_ttl_seconds": *in.ResponseCacheTTLSeconds})}); err != nil {
				return err
			}
		}
		if in.PayloadRetentionSeconds != nil {
			var value any
			if *in.PayloadRetentionSeconds >= 0 {
				value = *in.PayloadRetentionSeconds
			}
			if _, err := s.Store.Conn(txCtx).Exec(txCtx, `UPDATE applications SET payload_retention_seconds=$2 WHERE id=$1`, a.ID, value); err != nil {
				return err
			}
			if err := s.writeAuditTx(txCtx, r, audit.Entry{Action: "application.retention_update", ResourceType: "application", ResourceID: a.ID, AppID: a.ID,
				Summary: "Changed payload retention for application " + a.Name, After: mustJSON(map[string]any{"payload_retention_seconds": value})}); err != nil {
				return err
			}
		}
		action := "application.update"
		summary := "Updated application " + a.Name
		if (prevApp.BudgetUSD != a.BudgetUSD || prevApp.BudgetAlertPct != a.BudgetAlertPct) &&
			prevApp.Name == a.Name && prevApp.Disabled == a.Disabled &&
			prevApp.MaxInflight == a.MaxInflight && prevApp.Priority == a.Priority {
			action = "budget.update"
			summary = "Updated budget for application " + a.Name
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       action,
			ResourceType: "application",
			ResourceID:   a.ID,
			AppID:        a.ID,
			Summary:      summary,
			Before:       beforeSnap,
			After:        audit.ApplicationSnapshot(a),
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		if msg := applicationErrorMessage(err, ""); msg != "" {
			fail(w, r, 400, "invalid_application", msg, nil)
			return
		}
		fail(w, r, 409, "application_update_conflict", "application could not be updated", nil)
		return
	}
	if notFound {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	writeJSON(w, 200, a)
}
func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var notFound bool
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		app, beforeSnap := s.loadApplicationSnapshot(txCtx, id)
		ok, err := s.Store.DeleteApplication(txCtx, id)
		if err != nil {
			return err
		}
		if !ok {
			notFound = true
			return nil
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "application.delete",
			ResourceType: "application",
			ResourceID:   id,
			AppID:        id,
			Summary:      "Deleted application " + app.Name,
			Before:       beforeSnap,
		})
	})
	if isAuditFail(err) {
		fail(w, r, 500, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		fail(w, r, 409, "application_in_use", "application is referenced and cannot be deleted", nil)
		return
	}
	if notFound {
		fail(w, r, 404, "not_found", "application not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var notFound bool
	err := s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		p, beforeSnap := s.loadProfileSnapshot(txCtx, id)
		ok, err := s.Store.DeleteProfile(txCtx, id)
		if err != nil {
			return err
		}
		if !ok {
			notFound = true
			return nil
		}
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "profile.delete",
			ResourceType: "profile",
			ResourceID:   id,
			Summary:      "Deleted profile " + p.Name,
			Before:       beforeSnap,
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
		fail(w, r, 404, "not_found", "profile not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
