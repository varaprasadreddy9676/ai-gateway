package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/auth"
	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

func (srv *Server) actorName(r *http.Request) string {
	if id, ok := auth.IdentityFrom(r.Context()); ok {
		return id.ActorLabel()
	}
	return "admin"
}

func (srv *Server) writeAuditTx(ctx context.Context, r *http.Request, entry audit.Entry) error {
	if id, ok := auth.IdentityFrom(r.Context()); ok {
		if entry.Actor == "" {
			entry.Actor = id.ActorLabel()
		}
		if entry.AuthMethod == "" {
			entry.AuthMethod = id.AuthMethod
		}
	}
	if entry.Actor == "" {
		entry.Actor = srv.actorName(r)
	}
	if entry.RequestID == "" {
		entry.RequestID = requestIDFrom(r)
	}
	if entry.IP == "" {
		entry.IP = audit.ClientIP(r)
	}
	if entry.UserAgent == "" {
		entry.UserAgent = r.UserAgent()
	}
	if entry.Status == "" {
		entry.Status = "success"
	}
	return audit.WriteTx(ctx, srv.Store, entry)
}

func (srv *Server) recordAuditFailure(r *http.Request, action, resourceType, resourceID, errType, summary string) {
	_ = audit.Record(r.Context(), srv.Store, audit.Entry{
		Actor:        "anonymous",
		RequestID:    requestIDFrom(r),
		IP:           audit.ClientIP(r),
		UserAgent:    r.UserAgent(),
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Status:       "failure",
		ErrorType:    errType,
		Summary:      summary,
	})
}

func (srv *Server) loadAccountSnapshot(ctx context.Context, id string) (store.Account, json.RawMessage) {
	var a store.Account
	err := srv.Store.Conn(ctx).QueryRow(ctx,
		`SELECT id, name, engine, auth_method, config, state_volume, enabled, max_concurrency, health, group_name FROM accounts WHERE id=$1`, id).
		Scan(&a.ID, &a.Name, &a.Engine, &a.AuthMethod, &a.Config, &a.StateVolume, &a.Enabled, &a.MaxConcurrency, &a.Health, &a.GroupName)
	if err != nil {
		return store.Account{}, nil
	}
	return a, audit.AccountSnapshot(a)
}

func (srv *Server) loadApplicationSnapshot(ctx context.Context, id string) (store.Application, json.RawMessage) {
	var a store.Application
	err := srv.Store.Conn(ctx).QueryRow(ctx,
		`SELECT id, name, group_name, disabled, allow_workspaces, allow_workspace_writes, workspace_access_mode, workspace_runner_uid, workspace_runner_gid, max_inflight, priority, budget_usd, budget_alert_pct, budget_basis, task_retention_hours, request_retention_hours, file_retention_hours FROM applications WHERE id=$1`, id).
		Scan(&a.ID, &a.Name, &a.GroupName, &a.Disabled, &a.AllowWorkspaces, &a.AllowWorkspaceWrites, &a.WorkspaceAccessMode, &a.WorkspaceRunnerUID, &a.WorkspaceRunnerGID, &a.MaxInflight, &a.Priority, &a.BudgetUSD, &a.BudgetAlertPct, &a.BudgetBasis, &a.TaskRetentionHours, &a.RequestRetentionHours, &a.FileRetentionHours)
	if err != nil {
		return store.Application{}, nil
	}
	return a, audit.ApplicationSnapshot(a)
}

func (srv *Server) loadProfileSnapshot(ctx context.Context, id string) (store.Profile, json.RawMessage) {
	var p store.Profile
	var reqCaps, targets []byte
	err := srv.Store.Conn(ctx).QueryRow(ctx,
		`SELECT p.id, p.name, p.kind, p.capability, p.required_capabilities, p.defaults, p.timeout_s, p.policy,
		 COALESCE((SELECT jsonb_agg(jsonb_build_object('engine',t.engine,'model',t.model,'account_id',t.account_id,'effort',t.effort,'speed',t.speed,'allow_custom_model',t.allow_custom_model) ORDER BY t.position)
		           FROM profile_targets t WHERE t.profile_id=p.id),'[]'::jsonb)
		 FROM profiles p WHERE p.id=$1`, id).
		Scan(&p.ID, &p.Name, &p.Kind, &p.Capability, &reqCaps, &p.Defaults, &p.TimeoutS, &p.Policy, &targets)
	if err != nil {
		return store.Profile{}, nil
	}
	if len(reqCaps) > 0 {
		_ = json.Unmarshal(reqCaps, &p.RequiredCapabilities)
	}
	_ = json.Unmarshal(targets, &p.Targets)
	return p, audit.ProfileSnapshot(p)
}

func (srv *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := audit.DefaultLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > audit.MaxLimit {
			fail(w, r, http.StatusBadRequest, "invalid_filter", "limit must be between 1 and 200", nil)
			return
		}
		limit = n
	}
	var cursor int64
	if raw := strings.TrimSpace(q.Get("cursor")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			fail(w, r, http.StatusBadRequest, "invalid_filter", "cursor must be a positive integer", nil)
			return
		}
		cursor = n
	}
	from := strings.TrimSpace(q.Get("from"))
	if from != "" {
		if _, err := time.Parse(time.RFC3339, from); err != nil {
			fail(w, r, http.StatusBadRequest, "invalid_filter", "from must be RFC3339", nil)
			return
		}
	}
	to := strings.TrimSpace(q.Get("to"))
	if to != "" {
		if _, err := time.Parse(time.RFC3339, to); err != nil {
			fail(w, r, http.StatusBadRequest, "invalid_filter", "to must be RFC3339", nil)
			return
		}
	}
	status := strings.TrimSpace(q.Get("status"))
	if status != "" && status != "success" && status != "failure" {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "status must be success or failure", nil)
		return
	}
	include := strings.TrimSpace(q.Get("include"))
	if include != "" && include != "summary" && include != "full" {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "include must be summary or full", nil)
		return
	}

	appIDFilter := strings.TrimSpace(q.Get("app_id"))
	var appIDsScope []string
	if id, ok := auth.IdentityFrom(r.Context()); ok && id.Role == auth.RoleAppOwner {
		if appIDFilter != "" {
			if !id.CanAccessApp(appIDFilter) {
				fail(w, r, http.StatusForbidden, "forbidden", "access denied for application", nil)
				return
			}
		} else {
			appIDsScope = id.AppIDs
		}
	}

	res, err := audit.List(r.Context(), srv.Store.DB, audit.Filter{
		Limit:          limit,
		Cursor:         cursor,
		Actor:          strings.TrimSpace(q.Get("actor")),
		Action:         strings.TrimSpace(q.Get("action")),
		ResourceType:   strings.TrimSpace(q.Get("resource_type")),
		ResourceID:     strings.TrimSpace(q.Get("resource_id")),
		AppID:          appIDFilter,
		AppIDs:         appIDsScope,
		Status:         status,
		From:           from,
		To:             to,
		IncludeSummary: include == "summary",
	})
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (srv *Server) getAudit(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, r, http.StatusBadRequest, "invalid_filter", "audit id must be a positive integer", nil)
		return
	}
	item, err := audit.Get(r.Context(), srv.Store.DB, id)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, r, http.StatusNotFound, "not_found", "audit entry not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if id, ok := auth.IdentityFrom(r.Context()); ok && id.Role == auth.RoleAppOwner && !id.CanAccessApp(item.AppID) {
		fail(w, r, http.StatusForbidden, "forbidden", "access denied for application", nil)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func isAuditFail(err error) bool {
	return errors.Is(err, audit.ErrAuditFailed)
}
