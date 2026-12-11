package tasks_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func customSeed(t *testing.T, s seeded) {
	t.Helper()
	config := []byte(`{"command":["custom","--json"],"output":"json","text_path":"result.text","session_id_path":"result.session_id","usage_input_path":"usage.input_tokens","usage_output_path":"usage.output_tokens","resume_command":["custom","--json","--resume","{session_id}"]}`)
	if _, err := testDB.Exec(context.Background(), `UPDATE accounts SET engine='custom',auth_method='none',config=$2 WHERE id=$1`, s.accounts[0], config); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(context.Background(), `UPDATE profile_targets SET engine='custom',model='custom-model' WHERE profile_id=(SELECT id FROM profiles WHERE name=$1)`, s.profile); err != nil {
		t.Fatal(err)
	}
}

func TestCustomEngineRunsAndResumes(t *testing.T) {
	s := seed(t, 20)
	customSeed(t, s)
	startWorker(t)

	code, out := submit(t, s, "hello custom", "", 0)
	if code != http.StatusAccepted {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 15*time.Second)
	if text := taskResultText(t, id); !strings.Contains(text, "CUSTOM ANSWER:") || !strings.Contains(text, "hello custom") {
		t.Fatalf("custom result = %s", text)
	}

	sessionID, _ := createTestSession(t, s)
	code, out = submitWorkspaceTask(t, s, "first turn", "", "", sessionID, 0, nil)
	if code != http.StatusAccepted {
		t.Fatalf("session submit status=%d body=%v", code, out)
	}
	waitStatus(t, taskID(t, out), "succeeded", 15*time.Second)
	code, out = submitWorkspaceTask(t, s, "second turn", "", "", sessionID, 0, nil)
	if code != http.StatusAccepted {
		t.Fatalf("resume submit status=%d body=%v", code, out)
	}
	second := taskID(t, out)
	waitStatus(t, second, "succeeded", 15*time.Second)
	if text := taskResultText(t, second); !strings.Contains(text, "second turn") {
		t.Fatalf("resumed custom result = %s", text)
	}
}

func TestCustomEngineReceivesFiles(t *testing.T) {
	s := seed(t, 20)
	customSeed(t, s)
	startWorker(t)
	code, out := submitWorkspaceTask(t, s, "READ_INPUT notes.txt", "", "", "", 0, map[string]any{
		"files": []map[string]any{{"name": "notes.txt", "text": "custom-file-content"}},
	})
	if code != http.StatusAccepted {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 15*time.Second)
	if text := taskResultText(t, id); !strings.Contains(text, "FILE_CONTENT=custom-file-content") {
		t.Fatalf("custom file input = %s", text)
	}
}
