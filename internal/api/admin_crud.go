package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/accounts"
	"github.com/varaprasadreddy9676/ai-gateway/internal/apps"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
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

// nullableInt distinguishes an omitted field from an explicit JSON null. Retention
// overrides use null to inherit the global default, so update requests must be able to clear them.
type nullableInt struct {
	Set   bool
	Value *int
}

func (n *nullableInt) UnmarshalJSON(data []byte) error {
	n.Set = true
	if string(data) == "null" {
		n.Value = nil
		return nil
	}
	var v int
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	n.Value = &v
	return nil
}

func sameIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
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
		Name                  string      `json:"name"`
		GroupName             string      `json:"group_name"`
		Disabled              bool        `json:"disabled"`
		AllowWorkspaces       *bool       `json:"allow_workspaces"`
		AllowWorkspaceWrites  *bool       `json:"allow_workspace_writes"`
		MaxInflight           *int        `json:"max_inflight"`
		Priority              *int        `json:"priority"`
		BudgetUSD             *float64    `json:"budget_usd"`
		BudgetAlertPct        *int        `json:"budget_alert_pct"`
		BudgetBasis           *string     `json:"budget_basis"`
		WorkspaceAccessMode   *string     `json:"workspace_access_mode"`
		WorkspaceRunnerUID    *int        `json:"workspace_runner_uid"`
		WorkspaceRunnerGID    *int        `json:"workspace_runner_gid"`
		TaskRetentionHours    nullableInt `json:"task_retention_hours"`
		RequestRetentionHours nullableInt `json:"request_retention_hours"`
		FileRetentionHours    nullableInt `json:"file_retention_hours"`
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
	var taskRetention, requestRetention, fileRetention *int
	if err := s.Store.DB.QueryRow(r.Context(), `SELECT max_inflight, priority, allow_workspaces, allow_workspace_writes, budget_usd, budget_alert_pct, budget_basis, workspace_access_mode, workspace_runner_uid, workspace_runner_gid, task_retention_hours, request_retention_hours, file_retention_hours FROM applications WHERE id=$1`, a.ID).
		Scan(&maxInflight, &priority, &allowWorkspaces, &allowWorkspaceWrites, &budget, &alertPct, &budgetBasis, &wsMode, &wsUID, &wsGID, &taskRetention, &requestRetention, &fileRetention); err != nil {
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
		if (in.TaskRetentionHours.Set && !sameIntPtr(in.TaskRetentionHours.Value, taskRetention)) ||
			(in.RequestRetentionHours.Set && !sameIntPtr(in.RequestRetentionHours.Value, requestRetention)) ||
			(in.FileRetentionHours.Set && !sameIntPtr(in.FileRetentionHours.Value, fileRetention)) {
			fail(w, r, 403, "forbidden", "admin role required to modify retention", nil)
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
	if !in.TaskRetentionHours.Set {
		a.TaskRetentionHours = taskRetention
	} else {
		a.TaskRetentionHours = in.TaskRetentionHours.Value
	}
	if !in.RequestRetentionHours.Set {
		a.RequestRetentionHours = requestRetention
	} else {
		a.RequestRetentionHours = in.RequestRetentionHours.Value
	}
	if !in.FileRetentionHours.Set {
		a.FileRetentionHours = fileRetention
	} else {
		a.FileRetentionHours = in.FileRetentionHours.Value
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
