package api

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/varaprasadreddy9676/ai-gateway/internal/runner"
)

type workspaceRequest struct {
	Workspace string
	Write     bool
	Copy      bool
}

// validateWorkspaceRequest checks field combinations, deployment roots and application
// permissions. It returns status 0 when the request is valid; otherwise a status, error type and
// message the caller writes. invalidType is "invalid_task" or "invalid_session".
func (s *Server) validateWorkspaceRequest(r *http.Request, app string, in workspaceRequest, invalidType string) (int, string, string) {
	if in.Write && in.Workspace == "" {
		return 400, invalidType, "workspace_write requires workspace"
	}
	if in.Copy && in.Workspace == "" {
		return 400, invalidType, "workspace_copy requires workspace"
	}
	if in.Copy && in.Write {
		return 400, invalidType, "workspace_copy and workspace_write are mutually exclusive"
	}
	if in.Workspace == "" {
		return 0, "", ""
	}
	readRoot := strings.TrimSpace(os.Getenv("GW_WORKSPACE_ROOT"))
	writeRoot := strings.TrimSpace(os.Getenv("GW_WORKSPACE_RW_ROOT"))
	var allowRead, allowWrite bool
	err := s.Store.DB.QueryRow(r.Context(), `SELECT allow_workspaces, allow_workspace_writes FROM applications WHERE id=$1`, app).Scan(&allowRead, &allowWrite)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 500, "internal", "internal server error"
	}
	if (readRoot == "" && writeRoot == "") || !allowRead {
		return 403, "workspace_not_allowed", "workspace mounts are not allowed"
	}
	if in.Write && (writeRoot == "" || !allowWrite) {
		return 403, "workspace_write_not_allowed", "writable workspace mounts are not allowed"
	}
	if in.Copy && !allowWrite {
		return 403, "workspace_write_not_allowed", "workspace copy mode requires allow_workspace_writes"
	}
	if _, err = runner.ResolveWorkspaceFor(readRoot, writeRoot, in.Workspace, in.Write); err != nil {
		if errors.Is(err, runner.ErrWorkspaceNotAllowed) {
			return 403, "workspace_not_allowed", "workspace mounts are not allowed"
		}
		return 400, "invalid_workspace", "invalid workspace path"
	}
	return 0, "", ""
}
