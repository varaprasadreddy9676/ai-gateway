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

// Revoking a snapshot after submission but before dispatch must stop the task before any runner starts.
func TestRevokedSnapshotStopsQueuedTask(t *testing.T) {
	s := seed(t, 5)
	ctx := context.Background()
	snap := "snap_" + s.app
	if _, err := testDB.Exec(ctx, `INSERT INTO file_snapshots(id,application_id,file_ids,digest,expires_at) VALUES($1,$2,'{}',$3,now()+interval '1 hour')`, snap, s.app, strings.Repeat("c", 64)); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"profile": s.profile, "input": map[string]any{"instructions": "pinned", "snapshot_id": snap}})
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
	// Revoke while the task is still queued, then let a worker pick it up.
	if _, err := testDB.Exec(ctx, `UPDATE file_snapshots SET revoked_at=now() WHERE id=$1`, snap); err != nil {
		t.Fatal(err)
	}
	_, _, _ = startWorker(t)
	waitStatus(t, id, "failed", 30*time.Second)
	var errType string
	_ = testDB.QueryRow(ctx, `SELECT coalesce(error->>'type','') FROM tasks WHERE id=$1`, id).Scan(&errType)
	if errType != "input_unavailable" && errType != "snapshot_unavailable" {
		t.Fatalf("error type = %q", errType)
	}
	if cs := taskContainers(t, dockerClient, id); len(cs) != 0 {
		t.Fatalf("a runner started for a revoked snapshot: %d containers", len(cs))
	}
}
