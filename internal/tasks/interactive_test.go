package tasks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestInteractiveCustomTaskAcceptsInput(t *testing.T) {
	s := seed(t, 30)
	config := []byte(`{"command":["custom","--json","--interactive"],"output":"jsonl","text_path":"text","interactive":true,"events":{"question":"question"}}`)
	if _, err := testDB.Exec(context.Background(), `UPDATE accounts SET engine='custom',auth_method='none',config=$2 WHERE id=$1`, s.accounts[0], config); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(context.Background(), `UPDATE profile_targets SET engine='custom',model='custom-model' WHERE profile_id=(SELECT id FROM profiles WHERE name=$1)`, s.profile); err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	code, out := submit(t, s, "interactive question", "", 0)
	if code != http.StatusAccepted {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)

	deadline := time.Now().Add(10 * time.Second)
	for {
		var asked bool
		_ = testDB.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM task_events WHERE task_id=$1 AND type='question')`, id).Scan(&asked)
		if asked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("question event not emitted")
		}
		time.Sleep(100 * time.Millisecond)
	}

	body, _ := json.Marshal(map[string]string{"text": "hello"})
	req := httptest.NewRequest(http.MethodPost, "/v1/tasks/"+id+"/input", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	appServer.ServeHTTP(res, req)
	if res.Code != http.StatusAccepted {
		t.Fatalf("input status=%d body=%s", res.Code, res.Body.String())
	}

	waitStatus(t, id, "succeeded", 15*time.Second)
	if text := taskResultText(t, id); !strings.Contains(text, "INTERACTIVE ANSWER: hello") {
		t.Fatalf("interactive result = %s", text)
	}
}
