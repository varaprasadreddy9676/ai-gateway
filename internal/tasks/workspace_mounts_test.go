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

// A real runner container sees the pinned workspace at /mounts/<alias>, can read it, cannot write it,
// and sees only the aliases it was given. Edits made to the workspace after dispatch do not reach it.
func TestMountedWorkspaceIsReadableReadOnlyAndIsolated(t *testing.T) {
	s := seed(t, 30)
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("GW_WORKSPACES_DIR", dir)
	ws := "ws_" + s.app
	if err := os.MkdirAll(filepath.Join(dir, ws, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ws, "notes", "a.txt"), []byte("mounted-marker-7"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `INSERT INTO workspaces(id,application_id,quota_bytes,revision) VALUES($1,$2,1000,2)`, ws, s.app); err != nil {
		t.Fatal(err)
	}
	// a second workspace the task was NOT given must stay invisible
	other := "ws_other_" + s.app
	if err := os.MkdirAll(filepath.Join(dir, other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, other, "secret.txt"), []byte("not-for-this-task"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{
		"instructions": "MOUNT_PROBE docs notes/a.txt",
		"workspaces":   []map[string]any{{"id": ws, "alias": "docs"}},
	}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks?wait=60", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	_, _, _ = startWorker(t)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	result, _ := out["result"].(map[string]any)
	text, _ := result["text"].(string)
	if !strings.Contains(text, "MOUNT_CONTENT=mounted-marker-7") {
		t.Fatalf("mounted file not readable: %s", text)
	}
	if !strings.Contains(text, "MOUNT_WRITE=err:") || strings.Contains(text, "MOUNT_WRITE=ok") {
		t.Fatalf("mount was writable: %s", text)
	}
	if !strings.Contains(text, "MOUNT_LIST=docs") || strings.Contains(text, "docs,") || strings.Contains(text, other) || strings.Contains(text, "not-for-this-task") {
		t.Fatalf("task saw more than its alias: %s", text)
	}
	// the read-only attempt left nothing behind in the workspace itself
	if _, err := os.Stat(filepath.Join(dir, ws, ".gw-probe")); err == nil {
		t.Fatal("a write reached the live workspace")
	}
	// the per-attempt hard-link view is removed once the task is done
	deadline := time.Now().Add(10 * time.Second)
	for {
		entries, _ := os.ReadDir(filepath.Join(dir, ".views"))
		if len(entries) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("view left behind: %v", entries)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
