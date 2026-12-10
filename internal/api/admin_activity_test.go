package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func TestAdminTasksFilterAndPaging(t *testing.T) {
	ts, token := testServer(t)
	ctx := context.Background()
	app, account := "app-"+randomID(), "account-"+randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, app); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,$1,'codex','subscription',$1)`, account); err != nil {
		t.Fatal(err)
	}
	ids := []string{"task-" + randomID(), "task-" + randomID(), "task-" + randomID()}
	for i, id := range ids {
		status := "queued"
		if i == 2 {
			status = "running"
		}
		if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input,account_id,attempt,created_at,started_at) VALUES($1,$2,'p',$3,'{}',$4,$5,now()+($6::int * interval '1 second'),CASE WHEN $3='running' THEN now() ELSE NULL END)`, id, app, status, account, i+1, i); err != nil {
			t.Fatal(err)
		}
	}
	code, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/tasks?status=queued&application="+app+"&limit=1&offset=1", token, nil)
	if code != 200 {
		t.Fatalf("status=%d response=%v", code, out)
	}
	data := out["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("page=%v", data)
	}
	if data[0].(map[string]any)["id"] != ids[0] {
		t.Fatalf("wrong task page: %v", data)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO task_events(task_id,type,data) VALUES($1,'message', '{"api_key":"top-secret","text":"Bearer very-secret-bearer-token"}')`, ids[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE tasks SET result='{"text":"ok","input_tokens":3,"output_tokens":4,"files":[{"name":"summary.md","size":28}]}' WHERE id=$1`, ids[2]); err != nil {
		t.Fatal(err)
	}
	code, out = requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/tasks/"+ids[2], token, nil)
	if code != 200 {
		t.Fatalf("task detail status=%d: %v", code, out)
	}
	dataEvent := out["events"].([]any)[0].(map[string]any)["data"].(map[string]any)
	if dataEvent["api_key"] != "[REDACTED]" || dataEvent["text"] != "Bearer [REDACTED]" {
		t.Fatalf("event credentials were not redacted: %v", dataEvent)
	}
	artifacts := out["artifacts"].([]any)
	if len(artifacts) != 1 || artifacts[0].(map[string]any)["name"] != "summary.md" || artifacts[0].(map[string]any)["id"] != nil {
		t.Fatalf("task result artifacts were not included with unknown metadata: %v", artifacts)
	}
	code, out = requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/tasks/"+ids[0]+"/cancel", token, nil)
	if code != 200 || out["task"].(map[string]any)["status"] != "cancelled" {
		t.Fatalf("cancel response status=%d body=%v", code, out)
	}
}

func TestActivitySeriesBuckets(t *testing.T) {
	ts, token := testServer(t)
	ctx := context.Background()
	app := "app-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, app); err != nil {
		t.Fatal(err)
	}
	from := time.Now().UTC().Truncate(time.Hour).Add(-time.Hour)
	to := from.Add(3 * time.Hour)
	_, err := apiTestStore.DB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,status,input_tokens,output_tokens) VALUES($1,'p','chat',$2,'succeeded',4,5),($1,'p','chat',$2,'failed',7,8)`, app, from.Add(30*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	code, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/activity/series?bucket=hour&from="+from.Format(time.RFC3339)+"&to="+to.Format(time.RFC3339), token, nil)
	if code != 200 {
		t.Fatalf("status=%d response=%v", code, out)
	}
	data := out["data"].([]any)
	if len(data) != 3 {
		t.Fatalf("buckets=%v", data)
	}
	first := data[0].(map[string]any)
	if first["requests"].(float64) != 2 || first["failures"].(float64) != 1 || first["input_tokens"].(float64) != 11 {
		t.Fatalf("first bucket=%v", first)
	}
	if data[1].(map[string]any)["requests"].(float64) != 0 {
		t.Fatalf("empty bucket was omitted: %v", data)
	}
}

func TestAccountDetails(t *testing.T) {
	ts, token := testServer(t)
	ctx := context.Background()
	app, account := "app-"+randomID(), "account-"+randomID()
	for _, stmt := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO applications(id,name) VALUES($1,$1)`, []any{app}},
		{`INSERT INTO accounts(id,name,engine,auth_method,state_volume,login_expires_at) VALUES($1,$1,'codex','subscription',$1,now()+interval '1 day')`, []any{account}},
		{`INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, []any{app, account}},
		{`INSERT INTO account_jobs(account_id,kind,status,updated_at) VALUES($1,'check','done',now())`, []any{account}},
		{`INSERT INTO engine_versions(engine,installed,version,checked_at) VALUES('codex',true,'test-version',now())`, nil},
	} {
		if _, err := apiTestStore.DB.Exec(ctx, stmt.query, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}
	code, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/accounts/"+account+"/details", token, nil)
	if code != 200 {
		t.Fatalf("status=%d response=%v", code, out)
	}
	if out["engine_version"] != "test-version" || out["last_health_check"] == nil || len(out["applications"].([]any)) != 1 {
		t.Fatalf("details=%v", out)
	}
}

func TestApplicationDetails(t *testing.T) {
	ts, token := testServer(t)
	ctx := context.Background()
	app, account := "app-"+randomID(), "account-"+randomID()
	keyID := "key-" + randomID()
	for _, stmt := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO applications(id,name) VALUES($1,$1)`, []any{app}},
		{`INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,$1,'codex','subscription',$1)`, []any{account}},
		{`INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, []any{app, account}},
		{`INSERT INTO app_keys(id,application_id,prefix,key_hash,last_used_at) VALUES($1,$2,'gwk_test',decode(repeat('00',32),'hex'),now())`, []any{keyID, app}},
		{`INSERT INTO requests(application_id,profile,kind,started_at,status,input_tokens,output_tokens) VALUES($1,'p','chat',now(),'succeeded',3,4)`, []any{app}},
	} {
		if _, err := apiTestStore.DB.Exec(ctx, stmt.query, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}
	code, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/applications/"+app+"/details", token, nil)
	if code != 200 {
		t.Fatalf("status=%d response=%v", code, out)
	}
	if out["request_volume_7d"].(map[string]any)["requests"].(float64) != 1 || len(out["keys"].([]any)) != 1 {
		t.Fatalf("details=%v", out)
	}
	key := out["keys"].([]any)[0].(map[string]any)
	if key["created_at"] != nil || key["last_used_at"] == nil {
		t.Fatalf("key metadata=%v", key)
	}
}

type unreachableModelGW struct{}

func (unreachableModelGW) Sync(context.Context, modelgw.Account) error { return nil }
func (unreachableModelGW) Delete(context.Context, string) error        { return nil }
func (unreachableModelGW) Chat(context.Context, string, string, []modelgw.Message, int) (modelgw.Completion, error) {
	return modelgw.Completion{}, nil
}
func (unreachableModelGW) ChatStream(context.Context, string, string, []modelgw.Message, int, func(string) error) (modelgw.Completion, bool, error) {
	return modelgw.Completion{}, false, nil
}
func (unreachableModelGW) Embed(context.Context, string, string, []string) (modelgw.Embeddings, error) {
	return modelgw.Embeddings{}, nil
}
func (unreachableModelGW) Health(context.Context) error { return modelgw.ErrUnavailable }

func TestOverviewIssuesFromRealState(t *testing.T) {
	ts, token := testServerWithModelGW(t, unreachableModelGW{})
	ctx := context.Background()
	for _, row := range []struct {
		id, name         string
		expiry, cooldown string
	}{{"expired-" + randomID(), "Expired", "now()-interval '1 hour'", "NULL"}, {"cooldown-" + randomID(), "Cooldown", "NULL", "now()+interval '1 hour'"}} {
		query := `INSERT INTO accounts(id,name,engine,auth_method,state_volume,login_expires_at,cooldown_until) VALUES($1,$2,'codex','subscription',$1,` + row.expiry + `,` + row.cooldown + `)`
		if _, err := apiTestStore.DB.Exec(ctx, query, row.id, row.name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO services_heartbeat(name,version,started_at,last_seen,detail) VALUES('worker','test',now()-interval '2 minutes',now()-interval '2 minutes','stale')`); err != nil {
		t.Fatal(err)
	}
	code, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/overview", token, nil)
	if code != 200 {
		t.Fatalf("status=%d response=%v", code, out)
	}
	got := map[string]bool{}
	for _, raw := range out["issues"].([]any) {
		got[raw.(map[string]any)["type"].(string)] = true
	}
	for _, want := range []string{"login_expired", "account_cooldown", "worker_offline", "bifrost_unreachable"} {
		if !got[want] {
			t.Fatalf("missing %s issue: %v", want, out["issues"])
		}
	}
	if out["success_rate"] != nil {
		t.Fatalf("empty range success rate should be null: %v", out["success_rate"])
	}
}
