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

func mkWorkspace(t *testing.T, dir, id, app string, rev int, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(dir, id, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, id), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(context.Background(), `INSERT INTO workspaces(id,application_id,quota_bytes,revision) VALUES($1,$2,1000,$3)`, id, app, rev); err != nil {
		t.Fatal(err)
	}
}

func runMountTask(t *testing.T, s seeded, instructions string, mounts []map[string]any) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": instructions, "workspaces": mounts}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks?wait=60", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	result, _ := out["result"].(map[string]any)
	text, _ := result["text"].(string)
	return text
}

// Two jobs share one manual but each also mounts its own private workspace. Each sees only its own files.
func TestTwoJobsShareManualWithDifferentPrivateInputs(t *testing.T) {
	s := seed(t, 30)
	dir := t.TempDir()
	t.Setenv("GW_WORKSPACES_DIR", dir)
	manual, privA, privB := "ws_manual_"+s.app, "ws_a_"+s.app, "ws_b_"+s.app
	mkWorkspace(t, dir, manual, s.app, 1, map[string]string{"guide.txt": "shared-manual-text"})
	mkWorkspace(t, dir, privA, s.app, 1, map[string]string{"case.txt": "private-of-job-A"})
	mkWorkspace(t, dir, privB, s.app, 1, map[string]string{"case.txt": "private-of-job-B"})
	_, _, _ = startWorker(t)

	a := runMountTask(t, s, "MOUNT_PROBE manual guide.txt", []map[string]any{{"id": manual, "alias": "manual"}, {"id": privA, "alias": "private"}})
	b := runMountTask(t, s, "MOUNT_PROBE private case.txt", []map[string]any{{"id": manual, "alias": "manual"}, {"id": privB, "alias": "private"}})
	if !strings.Contains(a, "MOUNT_CONTENT=shared-manual-text") || !strings.Contains(a, "MOUNT_LIST=manual,private") || !strings.Contains(a, "MOUNT_WRITE=err:") {
		t.Fatalf("job A: %s", a)
	}
	if !strings.Contains(b, "MOUNT_CONTENT=private-of-job-B") || strings.Contains(b, "private-of-job-A") || strings.Contains(a, "private-of-job-B") {
		t.Fatalf("private inputs leaked across jobs:\nA=%s\nB=%s", a, b)
	}
	// the shared manual is untouched by either job
	if got, _ := os.ReadFile(filepath.Join(dir, manual, "guide.txt")); string(got) != "shared-manual-text" {
		t.Fatalf("manual changed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, manual, ".gw-probe")); err == nil {
		t.Fatal("a job wrote into the shared manual")
	}
}

// If the second of two mounts cannot be prepared, nothing is left behind and no runner starts.
func TestFailedMountPreparationLeavesNoPartialEnvironment(t *testing.T) {
	s := seed(t, 5)
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("GW_WORKSPACES_DIR", dir)
	good, revoked := "ws_good_"+s.app, "ws_revoked_"+s.app
	mkWorkspace(t, dir, good, s.app, 1, map[string]string{"a.txt": "a"})
	mkWorkspace(t, dir, revoked, s.app, 1, map[string]string{"b.txt": "b"})
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "x", "workspaces": []map[string]any{{"id": good, "alias": "one"}, {"id": revoked, "alias": "two"}}}})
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
	if _, err := testDB.Exec(ctx, `UPDATE workspaces SET state='deleting' WHERE id=$1`, revoked); err != nil {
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
		t.Fatalf("runner started: %d", len(cs))
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, ".views")); len(entries) != 0 {
		t.Fatalf("partial mount environment left behind: %v", entries)
	}
}

// The resolved manifest (pinned revision, digest, mode, mount path) is part of the task a client reads back.
func TestTaskResponseExposesResolvedMountManifest(t *testing.T) {
	s := seed(t, 5)
	dir := t.TempDir()
	t.Setenv("GW_WORKSPACES_DIR", dir)
	ws := "ws_m_" + s.app
	mkWorkspace(t, dir, ws, s.app, 4, map[string]string{"a.txt": "a"})
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "x", "workspaces": []map[string]any{{"id": ws, "alias": "docs"}}}})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	id := taskID(t, out)
	get := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+id, nil)
	get.Header.Set("Authorization", "Bearer "+s.key)
	gr := httptest.NewRecorder()
	appServer.ServeHTTP(gr, get)
	var task struct {
		Input struct {
			Mounts []map[string]any `json:"workspace_mounts"`
		} `json:"input"`
	}
	if err := json.Unmarshal(gr.Body.Bytes(), &task); err != nil || len(task.Input.Mounts) != 1 {
		t.Fatalf("manifest missing: %s", gr.Body.String())
	}
	m := task.Input.Mounts[0]
	if m["id"] != ws || m["alias"] != "docs" || m["revision"].(float64) != 4 || m["mode"] != "read" || m["mount_path"] != "/mounts/docs" || m["manifest_digest"] == nil {
		t.Fatalf("manifest: %v", m)
	}
}

func appCall(t *testing.T, s seeded, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	return res.Code, res.Body.String()
}

// A retained revision can be pinned after the workspace has moved on; an unretained one cannot.
func TestRetainedOlderRevisionCanBePinned(t *testing.T) {
	s := seed(t, 30)
	dir := t.TempDir()
	t.Setenv("GW_WORKSPACES_DIR", dir)
	id := "ws_ret_" + s.app
	mkWorkspace(t, dir, id, s.app, 1, map[string]string{"doc.txt": "version-one"})
	_, _, _ = startWorker(t)

	if code, body := appCall(t, s, "POST", "/v1/workspaces/"+id+"/revisions", `{"ttl_seconds":3600}`); code != 201 || !strings.Contains(body, `"revision":1`) {
		t.Fatalf("retain: %d %s", code, body)
	}
	// retaining again is idempotent
	if code, _ := appCall(t, s, "POST", "/v1/workspaces/"+id+"/revisions", ``); code != 200 {
		t.Fatalf("second retain: %d", code)
	}
	// the workspace moves on: files are replaced by rename (new inode), as the gateway does
	tmp := filepath.Join(dir, id, ".new")
	_ = os.WriteFile(tmp, []byte("version-two"), 0o644)
	if err := os.Rename(tmp, filepath.Join(dir, id, "doc.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(context.Background(), `UPDATE workspaces SET revision=2 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}

	old := runMountTask(t, s, "MOUNT_PROBE docs doc.txt", []map[string]any{{"id": id, "alias": "docs", "revision": 1}})
	if !strings.Contains(old, "MOUNT_CONTENT=version-one") {
		t.Fatalf("pinned revision 1 should see the old bytes: %s", old)
	}
	cur := runMountTask(t, s, "MOUNT_PROBE docs doc.txt", []map[string]any{{"id": id, "alias": "docs"}})
	if !strings.Contains(cur, "MOUNT_CONTENT=version-two") {
		t.Fatalf("current revision should see new bytes: %s", cur)
	}
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "x", "workspaces": []map[string]any{{"id": id, "alias": "docs", "revision": 7}}}})
	if code, resp := appCall(t, s, "POST", "/v1/tasks", string(body)); code != 409 || !strings.Contains(resp, "revision_unavailable") {
		t.Fatalf("unretained revision: %d %s", code, resp)
	}
	// releasing it makes the old revision unavailable again
	if code, _ := appCall(t, s, "DELETE", "/v1/workspaces/"+id+"/revisions/1", ""); code != 204 {
		t.Fatalf("release: %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, ".retained", id, "1")); err == nil {
		t.Fatal("retained tree not removed")
	}
	body, _ = json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "x", "workspaces": []map[string]any{{"id": id, "alias": "docs", "revision": 1}}}})
	if code, _ := appCall(t, s, "POST", "/v1/tasks", string(body)); code != 409 {
		t.Fatalf("released revision should be unavailable: %d", code)
	}
}
