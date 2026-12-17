package tasks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A workspace that changes between submission and dispatch must stop the task before any runner starts:
// the pinned revision is a promise about what the agent will read.
func TestChangedWorkspaceRevisionStopsQueuedTask(t *testing.T) {
	s := seed(t, 5)
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("GW_WORKSPACES_DIR", dir)
	ws := "ws_" + s.app
	if err := os.MkdirAll(filepath.Join(dir, ws), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `INSERT INTO workspaces(id,application_id,quota_bytes,revision) VALUES($1,$2,1000,3)`, ws, s.app); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "pinned", "workspaces": []map[string]any{{"id": ws, "revision": 3, "alias": "docs"}}}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code >= 300 {
		t.Fatalf("submit: %d %s", res.Code, res.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	id := taskID(t, out)
	if _, err := testDB.Exec(ctx, `UPDATE workspaces SET revision=4 WHERE id=$1`, ws); err != nil {
		t.Fatal(err)
	}
	_, _, _ = startWorker(t)
	waitStatus(t, id, "failed", 30*time.Second)
	var code string
	_ = testDB.QueryRow(ctx, `SELECT coalesce(error->>'error_code','') FROM tasks WHERE id=$1`, id).Scan(&code)
	if code != "workspace_unavailable" {
		t.Fatalf("error code = %q", code)
	}
	if cs := taskContainers(t, dockerClient, id); len(cs) != 0 {
		t.Fatalf("a runner started for a changed workspace: %d containers", len(cs))
	}
}

// If the pinned analysis runtime stops being configured between submission and dispatch, the task must
// stop before any runner starts rather than silently run on a different image.
func TestAnalysisRuntimeRemovedBeforeDispatchStopsTask(t *testing.T) {
	s := seed(t, 5)
	t.Setenv("GW_ANALYSIS_IMAGE", "gw/analysis@sha256:"+strings.Repeat("d", 64))
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "crunch", "analysis": map[string]any{"allow_code_execution": true, "seed": 7}}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code >= 300 {
		t.Fatalf("submit: %d %s", res.Code, res.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	id := taskID(t, out)
	t.Setenv("GW_ANALYSIS_IMAGE", "")
	_, _, _ = startWorker(t)
	waitStatus(t, id, "failed", 30*time.Second)
	var code string
	_ = testDB.QueryRow(context.Background(), `SELECT coalesce(error->>'error_code','') FROM tasks WHERE id=$1`, id).Scan(&code)
	if code != "analysis_runtime_unavailable" {
		t.Fatalf("error code = %q", code)
	}
	if cs := taskContainers(t, dockerClient, id); len(cs) != 0 {
		t.Fatalf("a runner started: %d", len(cs))
	}
}
