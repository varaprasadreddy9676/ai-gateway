package tasks_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
)

func TestScrubPayloadsHonoursAppPolicyAndCeiling(t *testing.T) {
	requireTaskDatabase(t)
	ctx := context.Background()
	now := time.Now().UTC()
	p := fmt.Sprintf("scrub-%d", now.UnixNano())
	short, inherit, wide := p+"-short", p+"-inherit", p+"-wide"
	for _, app := range []string{short, inherit, wide} {
		if _, err := testDB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, app); err != nil {
			t.Fatal(err)
		}
	}
	// short keeps content one hour; wide asks for 100 days but the 24h ceiling must win.
	if _, err := testDB.Exec(ctx, `UPDATE applications SET payload_retention_seconds=3600 WHERE id=$1`, short); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `UPDATE applications SET payload_retention_seconds=8640000 WHERE id=$1`, wide); err != nil {
		t.Fatal(err)
	}
	const marker = "SYNTHETIC-SECRET-MARKER"
	twoHours, twoDays := now.Add(-2*time.Hour), now.Add(-48*time.Hour)
	type row struct {
		id, app, status string
		finished        time.Time
	}
	rows := []row{
		{p + "-s-ok", short, "succeeded", twoHours}, {p + "-s-fail", short, "failed", twoHours},
		{p + "-s-cancel", short, "cancelled", twoHours}, {p + "-i-ok", inherit, "succeeded", twoHours},
		{p + "-w-ok", wide, "succeeded", twoDays},
	}
	for _, r := range rows {
		if _, err := testDB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input,result,error,finished_at) VALUES($1,$2,'p',$3,$4,$4,$5,$6)`,
			r.id, r.app, r.status, `{"instructions":"`+marker+`"}`, `{"type":"x","message":"`+marker+`"}`, r.finished); err != nil {
			t.Fatal(err)
		}
		if _, err := testDB.Exec(ctx, `INSERT INTO task_events(task_id,type,data) VALUES($1,'log',$2)`, r.id, `{"line":"`+marker+`"}`); err != nil {
			t.Fatal(err)
		}
		if _, err := testDB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,task_id,started_at,status,request_body,response_body) VALUES($1,$2,'task',$3,$4,'succeeded',$5,$5)`,
			r.app, p, r.id, r.finished, `{"text":"`+marker+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	// An abandoned (still running) task is never scrubbed while it can still execute.
	if _, err := testDB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input) VALUES($1,$2,'p','running',$3)`, p+"-running", short, `{"instructions":"`+marker+`"}`); err != nil {
		t.Fatal(err)
	}

	worker := tasks.NewWorker(testDB, nil)
	for i := 0; i < 2; i++ { // the second pass proves a restart mid-cleanup is harmless
		if _, _, err := worker.ScrubPayloads(ctx, 24*time.Hour, now); err != nil {
			t.Fatal(err)
		}
	}
	holdsMarker := func(id string) bool {
		var n int
		_ = testDB.QueryRow(ctx, `SELECT (SELECT count(*) FROM tasks WHERE id=$1 AND (input::text LIKE '%'||$2||'%' OR result::text LIKE '%'||$2||'%' OR error::text LIKE '%'||$2||'%'))
			+ (SELECT count(*) FROM task_events WHERE task_id=$1 AND data::text LIKE '%'||$2||'%')
			+ (SELECT count(*) FROM requests WHERE task_id=$1 AND (request_body::text LIKE '%'||$2||'%' OR response_body::text LIKE '%'||$2||'%'))`, id, marker).Scan(&n)
		return n > 0
	}
	for _, id := range []string{p + "-s-ok", p + "-s-fail", p + "-s-cancel", p + "-w-ok"} {
		if holdsMarker(id) {
			t.Errorf("%s still holds content after its retention window", id)
		}
	}
	if !holdsMarker(p + "-i-ok") {
		t.Error("an application inheriting the 24h ceiling must keep a 2h-old payload")
	}
	if !holdsMarker(p + "-running") {
		t.Error("a running task must keep its input")
	}
	// Metadata survives.
	var status string
	if err := testDB.QueryRow(ctx, `SELECT status FROM tasks WHERE id=$1`, p+"-s-fail").Scan(&status); err != nil || status != "failed" {
		t.Fatalf("metadata lost: %q %v", status, err)
	}
	var errType string
	_ = testDB.QueryRow(ctx, `SELECT coalesce(error->>'type','') FROM tasks WHERE id=$1`, p+"-s-fail").Scan(&errType)
	if errType != "x" || strings.Contains(errType, marker) {
		t.Errorf("error type should be kept, got %q", errType)
	}
}
