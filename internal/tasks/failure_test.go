package tasks_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestFallbackToSecondAccountOnRateLimit(t *testing.T) {
	tag := fmt.Sprint(time.Now().UnixNano())
	s := seed(t, 30, "rate-a-"+tag, "rate-b-"+tag)
	if _, err := testDB.Exec(context.Background(), "UPDATE accounts SET config=$2 WHERE id=$1", s.accounts[1], []byte(`{"fakecli_auth_failure":false}`)); err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	_, out := submit(t, s, "FAIL_RATE then fallback", "", 0)
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 10*time.Second)

	var account string
	if err := testDB.QueryRow(context.Background(), "SELECT account_id FROM tasks WHERE id=$1", id).Scan(&account); err != nil {
		t.Fatal(err)
	}
	if account != s.accounts[1] {
		t.Fatalf("ran on %q, want the second account %q", account, s.accounts[1])
	}
	var streak int
	if err := testDB.QueryRow(context.Background(), "SELECT failure_streak FROM accounts WHERE id=$1", s.accounts[0]).Scan(&streak); err != nil || streak == 0 {
		t.Fatalf("rate-limited account failure streak=%d err=%v", streak, err)
	}
}

func TestNonAccountFailureDoesNotCoolDown(t *testing.T) {
	tag := fmt.Sprint(time.Now().UnixNano())
	s := seed(t, 30, "model-"+tag)
	startWorker(t)
	_, out := submit(t, s, "FAIL_MODEL boom", "", 0)
	id := taskID(t, out)
	waitStatus(t, id, "failed", 10*time.Second)

	var streak int
	var cooldown *time.Time
	if err := testDB.QueryRow(context.Background(), "SELECT failure_streak, cooldown_until FROM accounts WHERE id=$1", s.accounts[0]).Scan(&streak, &cooldown); err != nil {
		t.Fatal(err)
	}
	if streak != 0 || cooldown != nil {
		t.Fatalf("invalid request cooled the account down: streak=%d cooldown=%v", streak, cooldown)
	}

	var raw []byte
	if err := testDB.QueryRow(context.Background(), "SELECT data FROM task_events WHERE task_id=$1 AND type='attempt_failed' ORDER BY id DESC LIMIT 1", id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var event map[string]any
	if err := json.Unmarshal(raw, &event); err != nil {
		t.Fatal(err)
	}
	if event["kind"] != "invalid_request" {
		t.Fatalf("attempt_failed kind = %v, want invalid_request (event %s)", event["kind"], raw)
	}
}
