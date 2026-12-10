package tasks_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestToolEventsRecordedInTimeline(t *testing.T) {
	s := seed(t, 20)
	startWorker(t)
	code, out := submit(t, s, "TOOL_EVENT inspect the workspace", "", 0)
	if code != http.StatusAccepted {
		t.Fatalf("submit status=%d body=%v", code, out)
	}
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 15*time.Second)

	rows, err := testDB.Query(context.Background(), `SELECT type, data FROM task_events WHERE task_id=$1 AND type IN ('tool_call','tool_result','reasoning') ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]string{}
	for rows.Next() {
		var typ string
		var data []byte
		if err := rows.Scan(&typ, &data); err != nil {
			t.Fatal(err)
		}
		seen[typ] = string(data)
	}
	for typ, want := range map[string]string{
		"tool_call":   "echo tool",
		"tool_result": "tool-output",
		"reasoning":   "tool reasoning",
	} {
		if !strings.Contains(seen[typ], want) {
			t.Fatalf("%s event missing %q: %v", typ, want, seen)
		}
	}
}
