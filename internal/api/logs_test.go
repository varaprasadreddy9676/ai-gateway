package api

import (
	"context"
	"net/http"
	"strconv"
	"testing"
)

func TestAdminLogsFiltersAndPolls(t *testing.T) {
	if apiTestStore == nil {
		t.Skip("PostgreSQL via Docker is unavailable")
	}
	ts, admin := testServerWithModelGW(t, &fakeModelBackend{})
	base := ts.URL
	ctx := context.Background()
	if _, err := apiTestStore.DB.Exec(ctx, `DELETE FROM log_events`); err != nil {
		t.Fatal(err)
	}
	var first int64
	if err := apiTestStore.DB.QueryRow(ctx, `INSERT INTO log_events(at,level,service,message,attrs) VALUES(now()-interval '2 seconds','warn','worker','first','{"task_id":"t1"}') RETURNING id`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO log_events(at,level,service,message) VALUES(now()-interval '1 second','error','gateway','second'),(now(),'info','worker','third')`); err != nil {
		t.Fatal(err)
	}
	status, out := requestJSON(t, http.MethodGet, base+"/admin/v1/logs?limit=10", admin, nil)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%v", status, out)
	}
	logs, _ := out["logs"].([]any)
	if len(logs) != 3 {
		t.Fatalf("logs = %v", logs)
	}
	firstRow := logs[0].(map[string]any)
	if firstRow["message"] != "third" {
		t.Fatalf("newest first = %v", logs)
	}
	status, out = requestJSON(t, http.MethodGet, base+"/admin/v1/logs?after="+itoa(first)+"&service=worker", admin, nil)
	if status != http.StatusOK || len(out["logs"].([]any)) != 1 {
		t.Fatalf("after/filter status=%d body=%v", status, out)
	}
	status, _ = requestJSON(t, http.MethodGet, base+"/admin/v1/logs?limit=0", admin, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("invalid limit status=%d", status)
	}
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}
