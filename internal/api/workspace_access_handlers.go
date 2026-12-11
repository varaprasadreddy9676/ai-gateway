package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/varaprasadreddy9676/ai-gateway/internal/audit"
	"github.com/varaprasadreddy9676/ai-gateway/internal/workspace"
)

type workspaceAccessOp struct {
	ID           string    `json:"id"`
	Actor        string    `json:"actor"`
	Mode         string    `json:"mode"`
	RunnerUID    int       `json:"runner_uid"`
	RunnerGID    int       `json:"runner_gid"`
	RootPath     string    `json:"root_path"`
	RelPath      string    `json:"rel_path"`
	ResolvedPath string    `json:"resolved_path"`
	Recursive    bool      `json:"recursive"`
	DirsUpdated  int       `json:"dirs_updated"`
	FilesUpdated int       `json:"files_updated"`
	Status       string    `json:"status"`
	Error        string    `json:"error,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

func (s *Server) getWorkspaceAccess(w http.ResponseWriter, r *http.Request) {
	appID, ok := appIDParamAllowed(w, r)
	if !ok {
		return
	}
	var mode string
	var uid, gid int
	err := s.Store.DB.QueryRow(r.Context(), `
		SELECT workspace_access_mode, workspace_runner_uid, workspace_runner_gid
		FROM applications WHERE id=$1`, appID).Scan(&mode, &uid, &gid)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, http.StatusNotFound, "not_found", "application not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}

	var lastOp *workspaceAccessOp
	var op workspaceAccessOp
	err = s.Store.DB.QueryRow(r.Context(), `
		SELECT id, actor, mode, runner_uid, runner_gid, root_path, rel_path, resolved_path, recursive, dirs_updated, files_updated, status, error, created_at
		FROM workspace_access_ops
		WHERE application_id=$1
		ORDER BY created_at DESC LIMIT 1`, appID).
		Scan(&op.ID, &op.Actor, &op.Mode, &op.RunnerUID, &op.RunnerGID, &op.RootPath, &op.RelPath, &op.ResolvedPath, &op.Recursive, &op.DirsUpdated, &op.FilesUpdated, &op.Status, &op.Error, &op.CreatedAt)
	if err == nil {
		lastOp = &op
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"application_id": appID,
		"mode":           mode,
		"runner_uid":     uid,
		"runner_gid":     gid,
		"roots": map[string]string{
			"read_root":  strings.TrimSpace(os.Getenv("GW_WORKSPACE_ROOT")),
			"write_root": strings.TrimSpace(os.Getenv("GW_WORKSPACE_RW_ROOT")),
		},
		"last_operation": lastOp,
	})
}

func (s *Server) applyWorkspaceAccess(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "id")
	var in struct {
		Root      string `json:"root"`
		Path      string `json:"path"`
		Recursive *bool  `json:"recursive"`
	}
	if !decode(w, r, &in) {
		return
	}
	recursive := true
	if in.Recursive != nil {
		recursive = *in.Recursive
	}

	var mode string
	var uid, gid int
	err := s.Store.DB.QueryRow(r.Context(), `
		SELECT workspace_access_mode, workspace_runner_uid, workspace_runner_gid
		FROM applications WHERE id=$1`, appID).Scan(&mode, &uid, &gid)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, r, http.StatusNotFound, "not_found", "application not found", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	if mode == workspace.ModeNone {
		fail(w, r, http.StatusBadRequest, "workspace_access_disabled", "set workspace_access_mode to acl_read or acl_write first", nil)
		return
	}

	req := workspace.ApplyRequest{
		Mode:      mode,
		RunnerUID: uid,
		RunnerGID: gid,
		ReadRoot:  strings.TrimSpace(os.Getenv("GW_WORKSPACE_ROOT")),
		WriteRoot: strings.TrimSpace(os.Getenv("GW_WORKSPACE_RW_ROOT")),
		ReqRoot:   in.Root,
		RelPath:   in.Path,
		Recursive: recursive,
	}
	res, applyErr := workspace.Apply(r.Context(), req, s.WorkspaceApplier)
	if applyErr != nil {
		statusCode := http.StatusBadRequest
		errType := "invalid_workspace"
		switch {
		case errors.Is(applyErr, workspace.ErrInvalidRoot):
			errType = "invalid_root"
		case errors.Is(applyErr, workspace.ErrRootNotConfigured):
			statusCode = http.StatusForbidden
			errType = "workspace_not_allowed"
		case errors.Is(applyErr, workspace.ErrWriteRequiresPath):
			errType = "invalid_workspace"
		case errors.Is(applyErr, workspace.ErrInvalidPath):
			errType = "invalid_workspace"
		default:
			statusCode = http.StatusInternalServerError
			errType = "acl_apply_failed"
		}
		_ = s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
			return s.writeAuditTx(txCtx, r, audit.Entry{
				Action:       "workspace_access.apply",
				ResourceType: "application",
				ResourceID:   appID,
				AppID:        appID,
				Status:       "failure",
				ErrorType:    errType,
				Summary:      "Failed workspace ACL apply: " + applyErr.Error(),
			})
		})
		fail(w, r, statusCode, errType, applyErr.Error(), nil)
		return
	}

	opID := randomID()
	now := time.Now().UTC()
	actor := s.actorName(r)
	op := workspaceAccessOp{
		ID:           opID,
		Actor:        actor,
		Mode:         mode,
		RunnerUID:    uid,
		RunnerGID:    gid,
		RootPath:     res.ResolvedRoot,
		RelPath:      strings.TrimSpace(in.Path),
		ResolvedPath: res.ResolvedPath,
		Recursive:    recursive,
		DirsUpdated:  res.DirsUpdated,
		FilesUpdated: res.FilesUpdated,
		Status:       "succeeded",
		CreatedAt:    now,
	}

	err = s.Store.WithTx(r.Context(), func(txCtx context.Context) error {
		if _, err := s.Store.Conn(txCtx).Exec(txCtx, `
			INSERT INTO workspace_access_ops
				(id, application_id, actor, mode, runner_uid, runner_gid, root_path, rel_path, resolved_path, recursive, dirs_updated, files_updated, status, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
			op.ID, appID, op.Actor, op.Mode, op.RunnerUID, op.RunnerGID, op.RootPath, op.RelPath, op.ResolvedPath, op.Recursive, op.DirsUpdated, op.FilesUpdated, op.Status, op.CreatedAt,
		); err != nil {
			return err
		}
		snap, _ := json.Marshal(op)
		return s.writeAuditTx(txCtx, r, audit.Entry{
			Action:       "workspace_access.apply",
			ResourceType: "application",
			ResourceID:   appID,
			AppID:        appID,
			Status:       "success",
			Summary:      "Applied " + mode + " ACLs on " + res.ResolvedPath,
			After:        snap,
		})
	})
	if isAuditFail(err) {
		fail(w, r, http.StatusInternalServerError, "audit_failed", "audit log write failed", nil)
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, op)
}
