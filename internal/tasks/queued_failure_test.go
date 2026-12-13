package tasks_test

import (
	"context"
	"testing"
	"time"
)

// A task that fails before it ever runs must still end its event stream.
func TestNoEligibleAccountEmitsTerminalEvent(t *testing.T) {
	s := seed(t, 5)
	if _, err := testDB.Exec(context.Background(), `UPDATE accounts SET enabled=false WHERE id=$1`, s.accounts[0]); err != nil {
		t.Fatal(err)
	}
	_, _, _ = startWorker(t)
	code, out := submit(t, s, "never runs", "", 0)
	if code >= 300 {
		t.Skipf("rejected at submit: %d %v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "failed", 30*time.Second)
	var events int
	if err := testDB.QueryRow(context.Background(), `SELECT count(*) FROM task_events WHERE task_id=$1 AND type='failed'`, id).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("terminal failed events = %d, want 1", events)
	}
}
