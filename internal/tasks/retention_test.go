package tasks_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
)

func requireTaskDatabase(t *testing.T) {
	t.Helper()
	if testDB == nil {
		t.Skip("PostgreSQL via Docker is unavailable")
	}
}

func TestRetentionFromEnv(t *testing.T) {
	t.Setenv("GW_TASK_RETENTION", "")
	t.Setenv("GW_REQUEST_RETENTION", "")
	got := tasks.RetentionFromEnv()
	if got.Tasks != 30*24*time.Hour || got.Requests != 90*24*time.Hour {
		t.Fatalf("defaults = %+v, want 720h tasks and 2160h requests", got)
	}

	t.Setenv("GW_TASK_RETENTION", "48h")
	t.Setenv("GW_REQUEST_RETENTION", "0")
	got = tasks.RetentionFromEnv()
	if got.Tasks != 48*time.Hour || got.Requests != 0 {
		t.Fatalf("explicit = %+v, want 48h tasks and disabled requests", got)
	}

	t.Setenv("GW_TASK_RETENTION", "not-a-duration")
	t.Setenv("GW_REQUEST_RETENTION", "-1h")
	got = tasks.RetentionFromEnv()
	if got.Tasks != 30*24*time.Hour || got.Requests != 90*24*time.Hour {
		t.Fatalf("invalid values = %+v, want defaults", got)
	}
}

func TestCleanupHistoryPrunesOldTasksAndRequests(t *testing.T) {
	requireTaskDatabase(t)
	ctx := context.Background()
	now := time.Now().UTC()
	prefix := fmt.Sprintf("ret-%d", now.UnixNano())
	old := now.Add(-40 * 24 * time.Hour)
	fresh := now.Add(-24 * time.Hour)

	if _, err := testDB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input,finished_at) VALUES
		($1||'-old-done','test-app','p','succeeded','{}',$2),
		($1||'-old-failed','test-app','p','failed','{}',$2),
		($1||'-fresh-done','test-app','p','succeeded','{}',$3),
		($1||'-old-running','test-app','p','running','{}',NULL)`, prefix, old, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `INSERT INTO task_events(task_id,type,data) VALUES
		($1||'-old-done','queued','{}'),
		($1||'-fresh-done','queued','{}')`, prefix); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,task_id,started_at,status) VALUES
		('test-app','retention-old','task',$1||'-old-done',$2,'succeeded'),
		('test-app','retention-detached','task',$1||'-old-failed',$3,'succeeded'),
		('test-app','retention-kept','task',NULL,$3,'succeeded')`, prefix, now.Add(-100*24*time.Hour), fresh); err != nil {
		t.Fatal(err)
	}

	worker := tasks.NewWorker(testDB, nil)
	deletedTasks, deletedRequests, err := worker.CleanupHistory(ctx, tasks.Retention{Tasks: 30 * 24 * time.Hour, Requests: 90 * 24 * time.Hour}, now)
	if err != nil {
		t.Fatalf("CleanupHistory: %v", err)
	}
	if deletedTasks < 2 {
		t.Fatalf("deletedTasks = %d, want at least the two old tasks", deletedTasks)
	}
	if deletedRequests < 1 {
		t.Fatalf("deletedRequests = %d, want at least the old request", deletedRequests)
	}

	for id, want := range map[string]bool{
		prefix + "-old-done":    false,
		prefix + "-old-failed":  false,
		prefix + "-fresh-done":  true,
		prefix + "-old-running": true,
	} {
		if got := taskExists(t, id); got != want {
			t.Fatalf("task %s exists = %v, want %v", id, got, want)
		}
	}

	var events int
	if err := testDB.QueryRow(ctx, `SELECT count(*) FROM task_events WHERE task_id IN ($1,$2)`, prefix+"-old-done", prefix+"-fresh-done").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("task_events rows = %d, want only the fresh task's event", events)
	}

	var oldRequests, detached, kept int
	if err := testDB.QueryRow(ctx, `SELECT count(*) FROM requests WHERE profile='retention-old'`).Scan(&oldRequests); err != nil {
		t.Fatal(err)
	}
	if err := testDB.QueryRow(ctx, `SELECT count(*) FROM requests WHERE profile='retention-detached' AND task_id IS NULL`).Scan(&detached); err != nil {
		t.Fatal(err)
	}
	if err := testDB.QueryRow(ctx, `SELECT count(*) FROM requests WHERE profile='retention-kept'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if oldRequests != 0 || detached != 1 || kept != 1 {
		t.Fatalf("requests old=%d detached=%d kept=%d, want 0/1/1", oldRequests, detached, kept)
	}
}

func TestCleanupHistoryIsDisabledByZeroRetention(t *testing.T) {
	requireTaskDatabase(t)
	ctx := context.Background()
	now := time.Now().UTC()
	id := fmt.Sprintf("ret-disabled-%d", now.UnixNano())
	if _, err := testDB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input,finished_at) VALUES($1,'test-app','p','succeeded','{}',$2)`, id, now.Add(-400*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	worker := tasks.NewWorker(testDB, nil)
	deletedTasks, deletedRequests, err := worker.CleanupHistory(ctx, tasks.Retention{}, now)
	if err != nil {
		t.Fatalf("CleanupHistory: %v", err)
	}
	if deletedTasks != 0 || deletedRequests != 0 {
		t.Fatalf("deletedTasks=%d deletedRequests=%d, want 0/0 when retention is disabled", deletedTasks, deletedRequests)
	}
	if !taskExists(t, id) {
		t.Fatal("disabled retention deleted a task")
	}
}

func taskExists(t *testing.T, id string) bool {
	t.Helper()
	var ok bool
	if err := testDB.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1)`, id).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestCleanupHistoryForAppsHonorsPerAppOverrides(t *testing.T) {
	requireTaskDatabase(t)
	ctx := context.Background()
	now := time.Now().UTC()
	prefix := fmt.Sprintf("ret-app-%d", now.UnixNano())
	shortApp := prefix + "-short"
	longApp := prefix + "-inherit"
	if _, err := testDB.Exec(ctx, `INSERT INTO applications(id,name,task_retention_hours,request_retention_hours) VALUES
		($1,'short',1,1),($2,'inherit',NULL,NULL)`, shortApp, longApp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = testDB.Exec(context.Background(), `DELETE FROM applications WHERE id IN ($1,$2)`, shortApp, longApp)
	})
	if _, err := testDB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input,finished_at) VALUES
		($1,$3,'p','succeeded','{}',$2),
		($1||'-inherit',$4,'p','succeeded','{}',$2)`, prefix, now.Add(-2*time.Hour), shortApp, longApp); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,status) VALUES
		($2,'p','task',$1,'succeeded'),($3,'p','task',$1,'succeeded')`, now.Add(-2*time.Hour), shortApp, longApp); err != nil {
		t.Fatal(err)
	}
	worker := tasks.NewWorker(testDB, nil)
	dt, dr, err := worker.CleanupHistoryForApps(ctx, tasks.Retention{Tasks: 30 * 24 * time.Hour, Requests: 90 * 24 * time.Hour}, now)
	if err != nil {
		t.Fatal(err)
	}
	if dt < 1 || dr < 1 {
		t.Fatalf("deleted tasks=%d requests=%d, want per-app short retention to delete", dt, dr)
	}
	var shortTasks, inheritedTasks int
	if err := testDB.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM tasks WHERE id=$1),
		(SELECT count(*) FROM tasks WHERE id=$1||'-inherit')`, prefix).Scan(&shortTasks, &inheritedTasks); err != nil {
		t.Fatal(err)
	}
	if shortTasks != 0 || inheritedTasks != 1 {
		t.Fatalf("short tasks=%d inherited tasks=%d, want 0/1", shortTasks, inheritedTasks)
	}
}
