package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionWorkspaceCreation(t *testing.T) {
	root, rwRoot := t.TempDir(), t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", root)
	t.Setenv("GW_WORKSPACE_RW_ROOT", rwRoot)
	for _, dir := range []string{filepath.Join(root, "repo"), filepath.Join(rwRoot, "repo")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	ts, admin := testServer(t)
	ctx := context.Background()
	base := ts.URL
	status, app := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{"name": "session-ws-" + randomID()})
	if status != http.StatusCreated {
		t.Fatalf("create app: status=%d body=%v", status, app)
	}
	appID := app["id"].(string)
	_, key := requestJSON(t, http.MethodPost, base+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{})
	appKey := key["key"].(string)
	profile := "session-ws-profile-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO profiles(id,name,kind,timeout_s) VALUES($1,$1,'agent',600)`, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE applications SET allow_workspaces=true WHERE id=$1`, appID); err != nil {
		t.Fatal(err)
	}

	status, session := requestJSON(t, http.MethodPost, base+"/v1/sessions", appKey, map[string]any{"profile": profile, "workspace": "repo"})
	if status != http.StatusCreated {
		t.Fatalf("create session: status=%d body=%v", status, session)
	}
	sessionID := session["id"].(string)
	status, got := requestJSON(t, http.MethodGet, base+"/v1/sessions/"+sessionID, appKey, nil)
	if status != http.StatusOK || got["workspace"] != "repo" {
		t.Fatalf("session: status=%d body=%v", status, got)
	}

	// Writable/copy need the write permission; write also needs the writable root.
	status, _ = requestJSON(t, http.MethodPost, base+"/v1/sessions", appKey, map[string]any{"profile": profile, "workspace": "repo", "workspace_write": true})
	if status != http.StatusForbidden {
		t.Fatalf("write without permission status=%d", status)
	}
	status, _ = requestJSON(t, http.MethodPost, base+"/v1/sessions", appKey, map[string]any{"profile": profile, "workspace": "repo", "workspace_copy": true})
	if status != http.StatusForbidden {
		t.Fatalf("copy without permission status=%d", status)
	}
	status, _ = requestJSON(t, http.MethodPost, base+"/v1/sessions", appKey, map[string]any{"profile": profile, "workspace": "repo", "workspace_copy": true, "workspace_write": true})
	if status != http.StatusBadRequest {
		t.Fatalf("copy+write status=%d", status)
	}
	status, _ = requestJSON(t, http.MethodPost, base+"/v1/sessions", appKey, map[string]any{"profile": profile, "workspace": "repo", "workspace_write": true})
	if status != http.StatusForbidden {
		t.Fatalf("write without writable root status=%d", status)
	}
	status, out := requestJSON(t, http.MethodPost, base+"/v1/sessions", appKey, map[string]any{"profile": profile, "workspace": "../escape"})
	errObj, _ := out["error"].(map[string]any)
	if status != http.StatusBadRequest || errObj["type"] != "invalid_workspace" {
		t.Fatalf("invalid workspace status=%d body=%v", status, out)
	}

	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE applications SET allow_workspace_writes=true WHERE id=$1`, appID); err != nil {
		t.Fatal(err)
	}
	status, copySession := requestJSON(t, http.MethodPost, base+"/v1/sessions", appKey, map[string]any{"profile": profile, "workspace": "repo", "workspace_copy": true})
	if status != http.StatusCreated {
		t.Fatalf("copy session status=%d body=%v", status, copySession)
	}
	status, got = requestJSON(t, http.MethodGet, base+"/v1/sessions/"+copySession["id"].(string), appKey, nil)
	if status != http.StatusOK || got["workspace_copy"] != true {
		t.Fatalf("copy session body=%v", got)
	}
	status, writeSession := requestJSON(t, http.MethodPost, base+"/v1/sessions", appKey, map[string]any{"profile": profile, "workspace": "repo", "workspace_write": true})
	if status != http.StatusCreated {
		t.Fatalf("write session status=%d body=%v", status, writeSession)
	}
}
