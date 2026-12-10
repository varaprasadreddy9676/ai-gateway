package tasks_test

import (
	"context"
	"net/http"
	"testing"
)

func TestSubmissionKeepsApplicationPriority(t *testing.T) {
	s := seed(t, 600)
	ctx := context.Background()
	if _, err := testDB.Exec(ctx, `UPDATE applications SET priority=1 WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	status, out := submit(t, s, "priority please", "", 0)
	if status != http.StatusAccepted {
		t.Fatalf("submit status = %d: %v", status, out)
	}
	id := taskID(t, out)

	var taskPriority int
	if err := testDB.QueryRow(ctx, `SELECT priority FROM tasks WHERE id=$1`, id).Scan(&taskPriority); err != nil {
		t.Fatal(err)
	}
	if taskPriority != 1 {
		t.Fatalf("task priority = %d, want 1", taskPriority)
	}
	var jobPriority int
	if err := testDB.QueryRow(ctx, `SELECT j.priority FROM river_job j JOIN tasks t ON t.river_job_id=j.id WHERE t.id=$1`, id).Scan(&jobPriority); err != nil {
		t.Fatal(err)
	}
	if jobPriority != 1 {
		t.Fatalf("river job priority = %d, want 1", jobPriority)
	}
}
