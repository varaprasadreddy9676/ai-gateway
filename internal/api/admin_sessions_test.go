package api

import (
	"context"
	"net/http"
	"testing"
)

func TestAdminSessionsListAndCleanup(t *testing.T) {
	ts, admin := testServer(t)
	ctx := context.Background()
	base := ts.URL

	app := "sess-app-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,'Session App')`, app); err != nil {
		t.Fatal(err)
	}
	account := "sess-account-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,'Session Account','codex','subscription',$1)`, account); err != nil {
		t.Fatal(err)
	}
	session := "sess-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO sessions(id,application_id,profile,engine,account_id,volume,last_used_at) VALUES($1,$2,'chat-fast','codex',$3,$4,now())`, session, app, account, "gw-ses-"+session); err != nil {
		t.Fatal(err)
	}

	status, out := requestJSON(t, http.MethodGet, base+"/admin/v1/sessions", admin, nil)
	if status != http.StatusOK {
		t.Fatalf("list status=%d body=%v", status, out)
	}
	rows, _ := out["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("sessions = %v", rows)
	}
	row := rows[0].(map[string]any)
	if row["application"] != "Session App" || row["account"] != "Session Account" || row["profile"] != "chat-fast" {
		t.Fatalf("session row = %v", row)
	}

	task := "sess-task-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input,session_id) VALUES($1,$2,'chat-fast','running','{}',$3)`, task, app, session); err != nil {
		t.Fatal(err)
	}
	status, _ = requestJSON(t, http.MethodDelete, base+"/admin/v1/sessions/"+session, admin, nil)
	if status != http.StatusConflict {
		t.Fatalf("busy session delete status=%d, want 409", status)
	}

	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE tasks SET status='succeeded' WHERE id=$1`, task); err != nil {
		t.Fatal(err)
	}
	status, out = requestJSON(t, http.MethodDelete, base+"/admin/v1/sessions/"+session, admin, nil)
	if status != http.StatusAccepted || out["status"] != "deleting" {
		t.Fatalf("delete status=%d body=%v", status, out)
	}
	var requested bool
	if err := apiTestStore.DB.QueryRow(ctx, `SELECT delete_requested FROM sessions WHERE id=$1`, session).Scan(&requested); err != nil || !requested {
		t.Fatalf("delete_requested=%v err=%v", requested, err)
	}
	if status, _ := requestJSON(t, http.MethodDelete, base+"/admin/v1/sessions/"+session, admin, nil); status != http.StatusAccepted {
		t.Fatalf("repeated delete status=%d, want idempotent 202", status)
	}
	if status, _ := requestJSON(t, http.MethodDelete, base+"/admin/v1/sessions/missing", admin, nil); status != http.StatusNotFound {
		t.Fatalf("missing session delete status=%d", status)
	}
}

func TestSystemExposesRuntimeConfig(t *testing.T) {
	t.Setenv("GW_ENV", "")
	t.Setenv("GW_WORKSPACE_ROOT", "/srv/workspaces")
	t.Setenv("GW_TASK_WORKERS", "7")
	t.Setenv("GW_WEBHOOK_ALLOW_PRIVATE", "")
	ts, admin := testServer(t)
	status, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/system", admin, nil)
	if status != http.StatusOK {
		t.Fatalf("system status=%d body=%v", status, out)
	}
	config, ok := out["config"].(map[string]any)
	if !ok {
		t.Fatalf("config missing: %v", out)
	}
	if config["workspace_root"] != "/srv/workspaces" || config["task_workers"] != float64(7) || config["log_format"] != "text" {
		t.Fatalf("config = %v", config)
	}
	if config["bifrost_configured"] != false || config["webhook_allow_private"] != false {
		t.Fatalf("config flags = %v", config)
	}
	if _, ok := config["task_retention"]; !ok {
		t.Fatalf("retention missing: %v", config)
	}
}
