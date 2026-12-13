package tasks_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	filedata "github.com/varaprasadreddy9676/ai-gateway/internal/files"
)

func TestWorkspaceCopyValidation(t *testing.T) {
	readRoot := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", readRoot)
	t.Setenv("GW_WORKSPACE_RW_ROOT", "")
	if err := os.MkdirAll(filepath.Join(readRoot, "repo"), 0755); err != nil {
		t.Fatal(err)
	}
	s := seed(t, 20)
	ctx := context.Background()
	update := func(read, write bool) {
		if _, err := testDB.Exec(ctx, `UPDATE applications SET allow_workspaces=$2, allow_workspace_writes=$3 WHERE id=$1`, s.app, read, write); err != nil {
			t.Fatal(err)
		}
	}

	code, out := submitWorkspaceTask(t, s, "copy", "", "", "", 0, map[string]any{"workspace_copy": true})
	errObj, _ := out["error"].(map[string]any)
	if code != http.StatusBadRequest || errObj["type"] != "invalid_task" {
		t.Fatalf("copy without workspace: status=%d body=%v", code, out)
	}
	code, out = submitWorkspaceTask(t, s, "copy", "repo", "", "", 0, map[string]any{"workspace_copy": true, "workspace_write": true})
	errObj, _ = out["error"].(map[string]any)
	if code != http.StatusBadRequest || errObj["type"] != "invalid_task" {
		t.Fatalf("copy with write: status=%d body=%v", code, out)
	}

	update(true, false)
	for _, mode := range []string{"isolated_copy", "isolated_build", "direct_write"} {
		code, out = submitWorkspaceTask(t, s, "denied", "repo", "", "", 0, map[string]any{"workspace_mode": mode})
		if code != http.StatusForbidden {
			t.Fatalf("unexpected %s status %d %v", mode, code, out)
		}
	}
	code, out = submitWorkspaceTask(t, s, "read", "repo", "", "", 0, map[string]any{"workspace_mode": "isolated_readonly"})
	if code != http.StatusAccepted {
		t.Fatalf("read mode %d %v", code, out)
	}
	var stored string
	if err := testDB.QueryRow(ctx, "SELECT input->>'workspace_mode' FROM tasks WHERE id=$1", taskID(t, out)).Scan(&stored); err != nil || stored != "isolated_readonly" {
		t.Fatal(stored, err)
	}
	code, out = submitWorkspaceTask(t, s, "copy", "repo", "", "", 0, map[string]any{"workspace_copy": true})
	errObj, _ = out["error"].(map[string]any)
	if code != http.StatusForbidden || errObj["type"] != "workspace_write_not_allowed" {
		t.Fatalf("copy without the write permission: status=%d body=%v", code, out)
	}

	update(true, true)
	code, out = submitWorkspaceTask(t, s, "copy", "repo", "", "", 0, map[string]any{"workspace_copy": true})
	if code != http.StatusAccepted {
		t.Fatalf("copy with permission: status=%d body=%v", code, out)
	}
	var copied, writable bool
	if err := testDB.QueryRow(ctx, `SELECT workspace_copy, workspace_writable FROM tasks WHERE id=$1`, taskID(t, out)).Scan(&copied, &writable); err != nil || !copied || writable {
		t.Fatalf("workspace_copy=%v workspace_writable=%v err=%v", copied, writable, err)
	}
}

func TestWorkspaceCopyEditsOnlyTheCopy(t *testing.T) {
	t.Setenv("GW_FILES_DIR", t.TempDir())
	readRoot := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", readRoot)
	t.Setenv("GW_WORKSPACE_RW_ROOT", "")
	repo := filepath.Join(readRoot, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	s := seed(t, 30)
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true, allow_workspace_writes=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	code, out := submitWorkspaceTask(t, s, "WRITE_WORKSPACE please", "repo", "", "", 0, map[string]any{"workspace_copy": true})
	if code != http.StatusAccepted {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 15*time.Second)
	if text := taskResultText(t, id); !strings.Contains(text, "WORKSPACE_WRITE=ok") {
		t.Fatalf("agent could not write the copy: %s", text)
	}
	if _, err := os.Stat(filepath.Join(repo, ".gw-write-probe")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source workspace was modified: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(repo, "notes.txt")); err != nil || string(data) != "original" {
		t.Fatalf("source file changed: %q %v", data, err)
	}

	server := httptest.NewServer(appServer)
	defer server.Close()
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/tasks/"+id+"/artifacts", nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var artifacts []filedata.Metadata
	if err := json.NewDecoder(res.Body).Decode(&artifacts); err != nil {
		res.Body.Close()
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("artifact list status=%d", res.StatusCode)
	}
	var diff *filedata.Metadata
	for i := range artifacts {
		if artifacts[i].Name == "changes.diff" {
			diff = &artifacts[i]
		}
	}
	if diff == nil {
		t.Fatalf("changes.diff missing from %+v", artifacts)
	}
	req, _ = http.NewRequest(http.MethodGet, server.URL+"/v1/files/"+diff.ID+"/content", nil)
	req.Header.Set("Authorization", "Bearer "+s.key)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(content), ".gw-write-probe") {
		t.Fatalf("diff status=%d body=%s", res.StatusCode, content)
	}
}
