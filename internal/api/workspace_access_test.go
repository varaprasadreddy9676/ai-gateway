package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceAccessEndpointsAndPermissionDenied(t *testing.T) {
	if apiTestStore == nil {
		t.Skip("postgres test store unavailable")
	}
	readRoot := t.TempDir()
	writeRoot := t.TempDir()
	outside := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", readRoot)
	t.Setenv("GW_WORKSPACE_RW_ROOT", writeRoot)

	if err := os.MkdirAll(filepath.Join(readRoot, "repo-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(readRoot, "repo-1", "a.go"), []byte("package a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(readRoot, "bad-link")); err != nil {
		t.Fatal(err)
	}

	tokFile := filepath.Join(t.TempDir(), "admin-token")
	if err := os.WriteFile(tokFile, []byte("ws-admin-tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	var appliedPaths []string
	srv := &Server{
		Store:      apiTestStore,
		AdminToken: tokFile,
		WorkspaceApplier: func(_ context.Context, path string, isDir bool, uid int, writable bool) error {
			appliedPaths = append(appliedPaths, path)
			return nil
		},
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	admin := "ws-admin-tok"

	st, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{
		"name":                  "ws-access-app",
		"allow_workspaces":      true,
		"workspace_access_mode": "acl_read",
		"workspace_runner_uid":  os.Getuid() + 5000,
		"workspace_runner_gid":  os.Getgid() + 5000,
	})
	if st != http.StatusCreated {
		t.Fatalf("create app status=%d body=%v", st, app)
	}
	appID := app["id"].(string)

	// GET workspace-access
	st, info := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/applications/"+appID+"/workspace-access", admin, nil)
	if st != http.StatusOK || info["mode"] != "acl_read" {
		t.Fatalf("get workspace-access status=%d body=%v", st, info)
	}

	// Symlink escape rejected
	st, bad := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications/"+appID+"/workspace-access/apply", admin, map[string]any{
		"root": readRoot,
		"path": "bad-link",
	})
	if st != http.StatusBadRequest {
		t.Fatalf("expected 400 for escaping symlink, got %d %v", st, bad)
	}

	// Clean apply succeeds & records operation + audit
	st, op := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications/"+appID+"/workspace-access/apply", admin, map[string]any{
		"root": readRoot,
		"path": "repo-1",
	})
	if st != http.StatusOK || op["status"] != "succeeded" || len(appliedPaths) == 0 {
		t.Fatalf("apply failed status=%d op=%v", st, op)
	}

	// Audit entry exists
	st, aud := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/audit?action=workspace_access.apply&app_id="+appID, admin, nil)
	if st != http.StatusOK {
		t.Fatalf("audit list status=%d", st)
	}
	raw, _ := json.Marshal(aud)
	if len(raw) == 0 || aud["items"] == nil || len(aud["items"].([]any)) == 0 {
		t.Fatalf("expected workspace_access.apply audit row, got %s", string(raw))
	}

	// App request referencing a 0700 directory whose owner != workspace_runner_uid returns 403 workspace_permission_denied
	st, keyResp := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})
	if st != http.StatusCreated {
		t.Fatalf("create key status=%d", st)
	}
	apiKey := keyResp["key"].(string)
	st, taskErr := requestJSON(t, http.MethodPost, ts.URL+"/v1/tasks", apiKey, map[string]any{
		"profile": "unused",
		"input":   map[string]any{"instructions": "hi", "workspace": "repo-1"},
	})
	if st != http.StatusForbidden {
		t.Fatalf("expected 403 workspace_permission_denied, got %d body=%v", st, taskErr)
	}
	errObj, _ := taskErr["error"].(map[string]any)
	if errObj["type"] != "workspace_permission_denied" {
		t.Fatalf("expected type workspace_permission_denied, got %v", taskErr)
	}
}
