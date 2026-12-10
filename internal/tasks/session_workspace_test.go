package tasks_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSessionWorkspaceInheritedByTask(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", root)
	t.Setenv("GW_WORKSPACE_RW_ROOT", "")
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("session-context"), 0644); err != nil {
		t.Fatal(err)
	}
	s := seed(t, 30)
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	sessionID, _ := createTestSession(t, s)
	if _, err := testDB.Exec(context.Background(), `UPDATE sessions SET workspace='repo' WHERE id=$1`, sessionID); err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	code, out := submitWorkspaceTask(t, s, "READ_FILE notes.txt", "", "", sessionID, 0, nil)
	if code != http.StatusAccepted {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 15*time.Second)
	if text := taskResultText(t, id); !strings.Contains(text, "FILE_CONTENT=session-context") {
		t.Fatalf("session workspace was not mounted: %s", text)
	}
	var stored string
	if err := testDB.QueryRow(context.Background(), `SELECT COALESCE(workspace,'') FROM tasks WHERE id=$1`, id).Scan(&stored); err != nil || stored != "repo" {
		t.Fatalf("task did not record the inherited workspace: %q err=%v", stored, err)
	}
}

func TestSessionWorkspacePinnedOnFirstTurn(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", root)
	t.Setenv("GW_WORKSPACE_RW_ROOT", "")
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("pinned-context"), 0644); err != nil {
		t.Fatal(err)
	}
	s := seed(t, 30)
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	sessionID, _ := createTestSession(t, s)
	startWorker(t)

	code, out := submitWorkspaceTask(t, s, "READ_FILE notes.txt", "repo", "", sessionID, 0, nil)
	if code != http.StatusAccepted {
		t.Fatalf("first turn status=%d body=%v", code, out)
	}
	waitStatus(t, taskID(t, out), "succeeded", 15*time.Second)
	var workspace string
	if err := testDB.QueryRow(context.Background(), `SELECT COALESCE(workspace,'') FROM sessions WHERE id=$1`, sessionID).Scan(&workspace); err != nil || workspace != "repo" {
		t.Fatalf("pinned workspace=%q err=%v", workspace, err)
	}

	code, out = submitWorkspaceTask(t, s, "READ_FILE notes.txt", "", "", sessionID, 0, nil)
	if code != http.StatusAccepted {
		t.Fatalf("second turn status=%d body=%v", code, out)
	}
	second := taskID(t, out)
	waitStatus(t, second, "succeeded", 15*time.Second)
	if text := taskResultText(t, second); !strings.Contains(text, "FILE_CONTENT=pinned-context") {
		t.Fatalf("pinned workspace was not inherited: %s", text)
	}
}

func TestSessionWorkspaceMismatchRejected(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GW_WORKSPACE_ROOT", root)
	t.Setenv("GW_WORKSPACE_RW_ROOT", "")
	for _, name := range []string{"repo", "other"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	s := seed(t, 20)
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET allow_workspaces=true WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	sessionID, _ := createTestSession(t, s)
	if _, err := testDB.Exec(context.Background(), `UPDATE sessions SET workspace='repo' WHERE id=$1`, sessionID); err != nil {
		t.Fatal(err)
	}
	code, out := submitWorkspaceTask(t, s, "read", "other", "", sessionID, 0, nil)
	errObj, _ := out["error"].(map[string]any)
	if code != http.StatusBadRequest || errObj["type"] != "workspace_session_mismatch" {
		t.Fatalf("mismatch status=%d body=%v", code, out)
	}
	if code, out := submitWorkspaceTask(t, s, "read", "repo", "", sessionID, 0, nil); code != http.StatusAccepted {
		t.Fatalf("matching workspace status=%d body=%v", code, out)
	}
}

func TestProfilePolicyReachesAgent(t *testing.T) {
	s := seed(t, 20)
	if _, err := testDB.Exec(context.Background(), `UPDATE profiles SET policy='{"sandbox":"read-only"}' WHERE name=$1`, s.profile); err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	code, out := submit(t, s, "policy check", "", 0)
	if code != http.StatusAccepted {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 15*time.Second)
	if text := taskResultText(t, id); !strings.Contains(text, "--sandbox read-only") {
		t.Fatalf("profile policy did not reach the agent: %s", text)
	}
}
