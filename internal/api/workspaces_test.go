package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wsDo(t *testing.T, f *mediaFixture, key, method, path, body string, headers map[string]string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest(method, f.ts.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	if body != "" && strings.HasPrefix(body, "{") && !strings.Contains(path, "/files/") && !strings.Contains(path, "/append/") {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func newWS(t *testing.T, f *mediaFixture, body string) string {
	t.Helper()
	status, _, out := wsDo(t, f, f.key, "POST", "/v1/workspaces", body, nil)
	if status != 201 {
		t.Fatalf("create: %d %s", status, out)
	}
	return jsonField(t, out, "id")
}

func TestWorkspaceLifecycleScopingAndCreateIdempotency(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	status, _, a := wsDo(t, f, f.key, "POST", "/v1/workspaces", `{"name":"notes"}`, map[string]string{"Idempotency-Key": "k1"})
	_, h, b := wsDo(t, f, f.key, "POST", "/v1/workspaces", `{"name":"notes"}`, map[string]string{"Idempotency-Key": "k1"})
	if status != 201 || a != b || h.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("idempotent create: %d %s vs %s", status, a, b)
	}
	if status, _, body := wsDo(t, f, f.key, "POST", "/v1/workspaces", `{"quota_bytes":999999999999}`, nil); status != 400 || !strings.Contains(body, "quota_bytes") {
		t.Fatalf("ceiling: %d %s", status, body)
	}
	id := jsonField(t, a, "id")
	other, otherKey := "ws-other-"+randomID(), "gwk_"+strings.Repeat("5", 32)
	_, _ = apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, other)
	insertKey(t, other, otherKey)
	for _, m := range [][2]string{{"GET", ""}, {"PATCH", ""}, {"DELETE", ""}, {"GET", "/tree"}, {"GET", "/files/x"}} {
		if status, _, _ := wsDo(t, f, otherKey, m[0], "/v1/workspaces/"+id+m[1], "", nil); status != 404 {
			t.Errorf("%s %s visible to another application: %d", m[0], m[1], status)
		}
	}
	for i := 0; i < 3; i++ {
		newWS(t, f, `{}`)
	}
	_, _, page := wsDo(t, f, f.key, "GET", "/v1/workspaces?limit=2", "", nil)
	var lst struct {
		Data      []map[string]any `json:"data"`
		NextAfter string           `json:"next_after"`
	}
	_ = json.Unmarshal([]byte(page), &lst)
	if len(lst.Data) != 2 || lst.NextAfter == "" {
		t.Fatalf("pagination: %s", page)
	}
	_, _, rest := wsDo(t, f, f.key, "GET", "/v1/workspaces?limit=50&after="+lst.NextAfter, "", nil)
	if !strings.Contains(rest, `"data"`) || strings.Contains(rest, lst.NextAfter) {
		t.Fatalf("after cursor: %s", rest)
	}
	if status, _, _ := wsDo(t, f, f.key, "DELETE", "/v1/workspaces/"+id, "", nil); status != 204 {
		t.Fatal(status)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("GW_WORKSPACES_DIR"), id)); !os.IsNotExist(err) {
		t.Fatal("deleted workspace left bytes behind")
	}
	if status, _, _ := wsDo(t, f, f.key, "GET", "/v1/workspaces/"+id, "", nil); status != 404 {
		t.Fatal("deleted workspace still visible")
	}
	// A deletion that failed half-way is retried by cleanup.
	stuck := newWS(t, f, `{}`)
	_, _ = apiTestStore.DB.Exec(context.Background(), `UPDATE workspaces SET state='deleting' WHERE id=$1`, stuck)
	if n := f.server().CleanupWorkspaces(context.Background()); n < 1 {
		t.Fatalf("cleanup finished %d", n)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("GW_WORKSPACES_DIR"), stuck)); !os.IsNotExist(err) {
		t.Fatal("cleanup left bytes")
	}
}

func (f *mediaFixture) server() *Server { return lastTestServer }

func TestWorkspaceFilesRevisionsQuotaAndPaths(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	id := newWS(t, f, `{"quota_bytes":100}`)
	base := "/v1/workspaces/" + id
	status, _, body := wsDo(t, f, f.key, "PUT", base+"/files/docs/a.txt", "hello", nil)
	if status != 200 || jsonField(t, body, "sha256") != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Fatalf("write: %d %s", status, body)
	}
	status, h, got := wsDo(t, f, f.key, "GET", base+"/files/docs/a.txt", "", nil)
	if status != 200 || got != "hello" || h.Get("X-Workspace-Revision") != "1" || !strings.Contains(h.Get("ETag"), "2cf24dba") {
		t.Fatalf("read: %d %q %v", status, got, h)
	}
	// An empty file is not a missing file.
	if status, _, _ := wsDo(t, f, f.key, "PUT", base+"/files/empty", "", nil); status != 200 {
		t.Fatalf("empty write %d", status)
	}
	if status, _, got := wsDo(t, f, f.key, "GET", base+"/files/empty", "", nil); status != 200 || got != "" {
		t.Fatalf("empty read %d %q", status, got)
	}
	if status, _, _ := wsDo(t, f, f.key, "GET", base+"/files/missing", "", nil); status != 404 {
		t.Fatalf("missing %d", status)
	}
	// Conditional writes: workspace revision is now 2.
	if status, _, body := wsDo(t, f, f.key, "PUT", base+"/files/docs/a.txt", "stale", map[string]string{"X-Expected-Revision": "1"}); status != 409 || !strings.Contains(body, "revision_conflict") {
		t.Fatalf("stale write: %d %s", status, body)
	}
	if status, _, _ := wsDo(t, f, f.key, "PUT", base+"/files/docs/a.txt", "hello world", map[string]string{"X-Expected-Revision": "2"}); status != 200 {
		t.Fatalf("fresh conditional write %d", status)
	}
	// Quota accounting: 11 bytes used; replace shrinks, overflow is refused without changing anything.
	if status, _, body := wsDo(t, f, f.key, "PUT", base+"/files/big", strings.Repeat("x", 95), nil); status != 413 || !strings.Contains(body, "quota_exceeded") {
		t.Fatalf("over quota: %d %s", status, body)
	}
	_, _, ws := wsDo(t, f, f.key, "GET", base, "", nil)
	if !strings.Contains(ws, `"used_bytes":11`) || !strings.Contains(ws, `"file_count":2`) {
		t.Fatalf("accounting after refusal: %s", ws)
	}
	wsDo(t, f, f.key, "PUT", base+"/files/docs/a.txt", "hi", nil)
	wsDo(t, f, f.key, "DELETE", base+"/files/empty", "", nil)
	_, _, ws = wsDo(t, f, f.key, "GET", base, "", nil)
	if !strings.Contains(ws, `"used_bytes":2`) || !strings.Contains(ws, `"file_count":1`) {
		t.Fatalf("accounting after replace/delete: %s", ws)
	}
	for _, bad := range []string{"a%5Cb", ".staging/x", "a//b", "./x"} {
		if status, _, _ := wsDo(t, f, f.key, "PUT", base+"/files/"+bad, "x", nil); status != 400 && status != 404 {
			t.Errorf("path %q accepted with %d", bad, status)
		}
	}
	// Tree listing with prefix and pagination.
	for _, p := range []string{"src/a", "src/b", "src/c", "other"} {
		wsDo(t, f, f.key, "PUT", base+"/files/"+p, "z", nil)
	}
	_, _, tree := wsDo(t, f, f.key, "GET", base+"/tree?prefix=src/&limit=2", "", nil)
	if strings.Count(tree, `"path"`) != 2 || !strings.Contains(tree, `"next_after":"src/b"`) {
		t.Fatalf("tree: %s", tree)
	}
}

func TestWorkspaceAppendIsIdempotentAndInsertsNoDelimiter(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	id := newWS(t, f, `{}`)
	url := "/v1/workspaces/" + id + "/append/log.txt"
	if status, _, _ := wsDo(t, f, f.key, "POST", url, "a", nil); status != 400 {
		t.Fatalf("append without a key: %d", status)
	}
	_, _, first := wsDo(t, f, f.key, "POST", url, "alpha", map[string]string{"Idempotency-Key": "e1"})
	wsDo(t, f, f.key, "POST", url, "beta", map[string]string{"Idempotency-Key": "e2"})
	// Replay of e1 after the workspace moved on: original outcome, nothing appended, no stale-revision error.
	status, h, replay := wsDo(t, f, f.key, "POST", url, "alpha", map[string]string{"Idempotency-Key": "e1", "X-Expected-Revision": "1"})
	if status != 200 || jsonField(t, replay, "sha256") != jsonField(t, first, "sha256") || numField(t, replay, "revision") != numField(t, first, "revision") || h.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay: %d %s", status, replay)
	}
	if status, _, body := wsDo(t, f, f.key, "POST", url, "different", map[string]string{"Idempotency-Key": "e1"}); status != 409 || !strings.Contains(body, "idempotency_conflict") {
		t.Fatalf("same key other payload: %d %s", status, body)
	}
	_, _, content := wsDo(t, f, f.key, "GET", "/v1/workspaces/"+id+"/files/log.txt", "", nil)
	if content != "alphabeta" {
		t.Fatalf("content %q (appends insert no delimiter and replays do not repeat)", content)
	}
	// A new key with a stale expected revision is refused.
	if status, _, _ := wsDo(t, f, f.key, "POST", url, "x", map[string]string{"Idempotency-Key": "e3", "X-Expected-Revision": "1"}); status != 409 {
		t.Fatalf("stale append: %d", status)
	}
	_ = fmt.Sprint
}

func TestTaskWorkspaceMountsValidation(t *testing.T) {
	t.Setenv("GW_WORKSPACES_DIR", t.TempDir())
	f := newMediaFixture(t)
	a, b := newWS(t, f, `{}`), newWS(t, f, `{}`)
	wsDo(t, f, f.key, "PUT", "/v1/workspaces/"+a+"/files/x.txt", "hello", nil)
	submit := func(key, workspaces string, extra string) (int, string) {
		status, _, body := wsDo(t, f, key, "POST", "/v1/tasks", `{"profile":"p","input":{"instructions":"go",`+extra+`"workspaces":`+workspaces+`}}`, nil)
		return status, body
	}
	cases := []struct{ name, ws, extra, want string }{
		{"duplicate alias", `[{"id":"` + a + `","alias":"docs"},{"id":"` + b + `","alias":"docs"}]`, "", "mount_alias_collision"},
		{"reserved alias", `[{"id":"` + a + `","alias":"out"}]`, "", "mount_alias_reserved"},
		{"bad alias", `[{"id":"` + a + `","alias":"../x"}]`, "", "invalid_mount"},
		{"write mode", `[{"id":"` + a + `","alias":"docs","mode":"write"}]`, "", "unsupported_mount_mode"},
		{"stale revision", `[{"id":"` + a + `","alias":"docs","revision":99}]`, "", "revision_unavailable"},
		{"missing workspace", `[{"id":"` + a + `","alias":"docs"},{"id":"ws_nope","alias":"more"}]`, "", "workspace_not_found"},
		{"legacy combination", `[{"id":"` + a + `","alias":"docs"}]`, `"workspace":"/tmp/x",`, "invalid_task"},
	}
	for _, c := range cases {
		if status, body := submit(f.key, c.ws, c.extra); status < 400 || !strings.Contains(body, c.want) {
			t.Errorf("%s: %d %s (want %s)", c.name, status, body, c.want)
		}
	}
	other, otherKey := "ws-mnt-"+randomID(), "gwk_"+strings.Repeat("6", 32)
	_, _ = apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, other)
	insertKey(t, other, otherKey)
	if status, body := submit(otherKey, `[{"id":"`+a+`","alias":"docs"}]`, ""); status != 404 || !strings.Contains(body, "workspace_not_found") {
		t.Errorf("another application's workspace: %d %s", status, body)
	}
	t.Setenv("GW_TASK_MAX_MOUNTS", "1")
	if status, body := submit(f.key, `[{"id":"`+a+`","alias":"one"},{"id":"`+b+`","alias":"two"}]`, ""); status != 413 || !strings.Contains(body, "too_many_mounts") {
		t.Errorf("mount count: %d %s", status, body)
	}
}

func TestAnalysisRuntimeDiscoveryAndTaskGuards(t *testing.T) {
	f := newMediaFixture(t)
	_, _, body := wsDo(t, f, f.key, "GET", "/v1/analysis/runtime", "", nil)
	if !strings.Contains(body, `"available":false`) || !strings.Contains(body, "opt-in") {
		t.Fatalf("default discovery: %s", body)
	}
	task := `{"profile":"p","input":{"instructions":"go","analysis":{"allow_code_execution":true}}}`
	if status, _, b := wsDo(t, f, f.key, "POST", "/v1/tasks", task, nil); status != 422 || !strings.Contains(b, "analysis_runtime_unavailable") {
		t.Fatalf("unconfigured: %d %s", status, b)
	}
	t.Setenv("GW_ANALYSIS_IMAGE", "gw/analysis@sha256:"+strings.Repeat("c", 64))
	if _, _, b := wsDo(t, f, f.key, "GET", "/v1/analysis/runtime", "", nil); !strings.Contains(b, `"available":true`) || !strings.Contains(b, "sha256:"+strings.Repeat("c", 64)) {
		t.Fatalf("configured discovery: %s", b)
	}
	if status, _, b := wsDo(t, f, f.key, "POST", "/v1/tasks", `{"profile":"p","input":{"instructions":"go","analysis":{}}}`, nil); status != 400 || !strings.Contains(b, "code_execution_not_permitted") {
		t.Fatalf("no explicit permission: %d %s", status, b)
	}
	if status, _, b := wsDo(t, f, f.key, "POST", "/v1/tasks", `{"profile":"p","input":{"instructions":"go","workspace_write":true,"analysis":{"allow_code_execution":true}}}`, nil); status != 400 {
		t.Fatalf("writable analysis: %d %s", status, b)
	}
}

// A text-only profile never launches generated code, even when the runtime is configured and the
// caller explicitly permits code execution.
func TestAnalysisNeedsAnAgentProfile(t *testing.T) {
	t.Setenv("GW_ANALYSIS_IMAGE", "gw/analysis@sha256:"+strings.Repeat("e", 64))
	f := newMediaFixture(t)
	textOnly, agent := "textonly-"+randomID(), "agent-"+randomID()
	for id, kind := range map[string]string{textOnly: "model", agent: "agent"} {
		if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO profiles(id,name,kind) VALUES($1,$1,$2)`, id, kind); err != nil {
			t.Fatal(err)
		}
	}
	body := func(p string) string {
		return `{"profile":"` + p + `","input":{"instructions":"go","analysis":{"allow_code_execution":true}}}`
	}
	if status, _, b := wsDo(t, f, f.key, "POST", "/v1/tasks", body(textOnly), nil); status != 422 || !strings.Contains(b, "profile_cannot_execute_code") {
		t.Fatalf("text-only profile: %d %s", status, b)
	}
	// an agent profile passes this gate (the test server has no queue, so it stops later)
	if _, _, b := wsDo(t, f, f.key, "POST", "/v1/tasks", body(agent), nil); strings.Contains(b, "profile_cannot_execute_code") {
		t.Fatalf("agent profile was refused: %s", b)
	}
}
