package tasks_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWritableWorkspaceRequiresPermission(t *testing.T) {
	readRoot := t.TempDir()
	writeRoot := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", readRoot)
	t.Setenv("GW_WORKSPACE_RW_ROOT", writeRoot)
	for _, dir := range []string{filepath.Join(readRoot, "ro-only"), filepath.Join(writeRoot, "rw-only"), filepath.Join(writeRoot, "repo")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	s := seed(t, 20)
	ctx := context.Background()
	update := func(read, write bool) {
		if _, err := testDB.Exec(ctx, `UPDATE applications SET allow_workspaces=$2, allow_workspace_writes=$3 WHERE id=$1`, s.app, read, write); err != nil {
			t.Fatal(err)
		}
	}

	code, out := submitWorkspaceTask(t, s, "write", "", "", "", 0, map[string]any{"workspace_write": true})
	errObj, _ := out["error"].(map[string]any)
	if code != http.StatusBadRequest || errObj["type"] != "invalid_task" {
		t.Fatalf("workspace_write without a workspace: status=%d body=%v", code, out)
	}

	update(true, false)
	code, out = submitWorkspaceTask(t, s, "write", "repo", "", "", 0, map[string]any{"workspace_write": true})
	errObj, _ = out["error"].(map[string]any)
	if code != http.StatusForbidden || errObj["type"] != "workspace_write_not_allowed" {
		t.Fatalf("without the write permission: status=%d body=%v", code, out)
	}

	update(true, true)
	code, out = submitWorkspaceTask(t, s, "write", "repo", "", "", 0, map[string]any{"workspace_write": true})
	if code != http.StatusAccepted {
		t.Fatalf("with the write permission: status=%d body=%v", code, out)
	}
	var stored bool
	if err := testDB.QueryRow(ctx, `SELECT workspace_writable FROM tasks WHERE id=$1`, taskID(t, out)).Scan(&stored); err != nil || !stored {
		t.Fatalf("workspace_writable=%v err=%v", stored, err)
	}

	// A writable request cannot point at a path that only exists under the read-only root.
	code, out = submitWorkspaceTask(t, s, "write", "ro-only", "", "", 0, map[string]any{"workspace_write": true})
	errObj, _ = out["error"].(map[string]any)
	if code != http.StatusBadRequest || errObj["type"] != "invalid_workspace" {
		t.Fatalf("writable path under the read-only root: status=%d body=%v", code, out)
	}

	// A read-only request can read a working copy that lives under the writable root.
	code, out = submitWorkspaceTask(t, s, "read", "rw-only", "", "", 0, nil)
	if code != http.StatusAccepted {
		t.Fatalf("read fallback: status=%d body=%v", code, out)
	}

	t.Setenv("GW_WORKSPACE_RW_ROOT", "")
	code, out = submitWorkspaceTask(t, s, "write", "repo", "", "", 0, map[string]any{"workspace_write": true})
	if code != http.StatusForbidden {
		t.Fatalf("writable without a writable root: status=%d body=%v", code, out)
	}
}

func TestWritableWorkspaceAgentCanWrite(t *testing.T) {
	writeRoot := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", "")
	t.Setenv("GW_WORKSPACE_RW_ROOT", writeRoot)
	repo := filepath.Join(writeRoot, "repo")
	if err := os.MkdirAll(repo, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(repo, 0777); err != nil {
		t.Fatal(err)
	}
	s := seed(t, 30)
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true, allow_workspace_writes=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	code, out := submitWorkspaceTask(t, s, "WRITE_WORKSPACE please", "repo", "", "", 0, map[string]any{"workspace_write": true})
	if code != http.StatusAccepted {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 15*time.Second)
	if text := taskResultText(t, id); !strings.Contains(text, "WORKSPACE_WRITE=ok") {
		t.Fatalf("agent could not write the workspace: %s", text)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".gw-write-probe"))
	if err != nil || string(data) != "x" {
		t.Fatalf("probe file = %q, %v", data, err)
	}
}

func TestReadOnlyWorkspaceAgentCannotWrite(t *testing.T) {
	writeRoot := t.TempDir()
	t.Setenv("GW_WORKSPACE_RW_ROOT", writeRoot)
	repo := filepath.Join(writeRoot, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	s := seed(t, 30)
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	code, out := submitWorkspaceTask(t, s, "WRITE_WORKSPACE please", "repo", "", "", 0, nil)
	if code != http.StatusAccepted {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 15*time.Second)
	if text := taskResultText(t, id); !strings.Contains(text, "WORKSPACE_WRITE=err") {
		t.Fatalf("read-only workspace was writable: %s", text)
	}
	if _, err := os.Stat(filepath.Join(repo, ".gw-write-probe")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("probe file exists after a read-only run: %v", err)
	}
}

func taskResultText(t *testing.T, id string) string {
	t.Helper()
	var raw []byte
	if err := testDB.QueryRow(context.Background(), `SELECT result FROM tasks WHERE id=$1`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result.Text
}
