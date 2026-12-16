package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func TestAdminTaskTraceIncludesRequestTimelineResponse(t *testing.T) {
	ts, token := testServer(t)
	ctx := context.Background()
	app, account, id := "app-"+randomID(), "account-"+randomID(), "task-"+randomID()
	for _, stmt := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO applications(id,name) VALUES($1,'Trace App')`, []any{app}},
		{`INSERT INTO accounts(id,name,engine,auth_method,state_volume) VALUES($1,'My Codex','codex','subscription',$1)`, []any{account}},
		{`INSERT INTO tasks(id,application_id,profile,session_id,status,input,output_schema,idempotency_key,client_request_id,result,created_at,started_at,finished_at) VALUES($1,$2,'assistant','session-1','succeeded',$3,'{"type":"object"}','idem-1','client-req-1',$4,now()-interval '2 seconds',now()-interval '1 second',now())`, []any{id, app, `{"instructions":"Explain this","files":[{"name":"notes.txt","text":"hello"}],"file_ids":[]}`, `{"text":"Answer **done**","structured":{"ok":true},"input_tokens":4,"output_tokens":9}`}},
		{`INSERT INTO task_events(task_id,type,data,created_at) VALUES($1,'attempt_started',$2,now()-interval '1 second'),($1,'delta','{"text":"Answer "}',now()-interval '500 milliseconds'),($1,'delta','{"text":"done"}',now()-interval '400 milliseconds'),($1,'result','{"text":"Answer done","input_tokens":4,"output_tokens":9}',now())`, []any{id, `{"account_id":"` + account + `","engine":"codex","model":"gpt-6.2-sol"}`}},
		{`INSERT INTO requests(application_id,profile,kind,task_id,started_at,status,attempts) VALUES($1,'assistant','task',$2,now()-interval '1 second','succeeded',$3)`, []any{app, id, json.RawMessage(`[ {"account_id":"` + account + `","engine":"codex","model":"gpt-6.2-sol","status":"succeeded"} ]`)}},
	} {
		if _, err := apiTestStore.DB.Exec(ctx, stmt.q, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}
	code, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/tasks/"+id, token, nil)
	if code != 200 {
		t.Fatalf("status=%d body=%v", code, out)
	}
	req := out["request"].(map[string]any)
	appInfo := req["application"].(map[string]any)
	if appInfo["name"] != "Trace App" || req["instructions"] != "Explain this" || req["client_request_id"] != "client-req-1" || req["idempotency_key"] != "idem-1" {
		t.Fatalf("request trace=%v", req)
	}
	if req["inline_files"].([]any)[0].(map[string]any)["text"] != "hello" {
		t.Fatalf("inline file missing: %v", req["inline_files"])
	}
	timeline := out["timeline"].([]any)
	if len(timeline) != 3 {
		t.Fatalf("timeline=%v", timeline)
	}
	start := timeline[0].(map[string]any)
	data := start["data"].(map[string]any)
	if data["account_name"] != "My Codex" || start["type"] != "attempt_started" {
		t.Fatalf("start event=%v", start)
	}
	delta := timeline[1].(map[string]any)
	deltaData := delta["data"].(map[string]any)
	if deltaData["text"] != "Answer done" || deltaData["count"].(float64) != 2 {
		t.Fatalf("merged delta=%v", delta)
	}
	response := out["response"].(map[string]any)
	if response["text"] != "Answer **done**" || response["structured"].(map[string]any)["ok"] != true {
		t.Fatalf("response=%v", response)
	}
	attempt := out["attempts"].([]any)[0].(map[string]any)
	if attempt["account"] != "My Codex" || attempt["model"] != "gpt-6.2-sol" || attempt["status"] != "succeeded" {
		t.Fatalf("attempt trace=%v", attempt)
	}
}

func TestAdminTaskTraceTruncatesLargeFiles(t *testing.T) {
	ts, token := testServer(t)
	ctx := context.Background()
	app, id := "app-"+randomID(), "task-"+randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, app); err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("x", (64<<10)+123)
	input, _ := json.Marshal(map[string]any{"instructions": "inspect", "files": []any{map[string]any{"name": "large.txt", "text": large}}})
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO tasks(id,application_id,profile,status,input) VALUES($1,$2,'p','queued',$3)`, id, app, input); err != nil {
		t.Fatal(err)
	}
	code, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/tasks/"+id, token, nil)
	if code != 200 {
		t.Fatalf("status=%d body=%v", code, out)
	}
	file := out["request"].(map[string]any)["inline_files"].([]any)[0].(map[string]any)
	if file["size"].(float64) != float64(len(large)) || file["truncated"] != true || len(file["text"].(string)) != 64<<10 {
		t.Fatalf("file trace size=%d truncated=%v text=%d", int(file["size"].(float64)), file["truncated"], len(file["text"].(string)))
	}
}

func TestAdminTaskTraceScopedToAdmin(t *testing.T) {
	ts, _ := testServer(t)
	code, _ := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/tasks/task-does-not-matter", "gwk_0123456789", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("application key status=%d, want 401", code)
	}
}

func TestAdminRequestDetailsBodyCaptureHonorsSetting(t *testing.T) {
	ts, token := testServer(t)
	ctx := context.Background()
	app := "app-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,'Body App')`, app); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := apiTestStore.DB.QueryRow(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,status,request_body,response_body) VALUES($1,'p','chat',now(),'succeeded','{"messages":[{"role":"user","content":"hello"}]}','{"text":"world"}') RETURNING id`, app).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GW_TRACE_BODIES", "false")
	code, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/requests/"+strconv.FormatInt(id, 10), token, nil)
	if code != 200 {
		t.Fatalf("status=%d body=%v", code, out)
	}
	if _, ok := out["request_body"]; ok {
		t.Fatalf("body returned while capture disabled: %v", out)
	}
	t.Setenv("GW_TRACE_BODIES", "true")
	code, out = requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/requests/"+strconv.FormatInt(id, 10), token, nil)
	if code != 200 {
		t.Fatalf("status=%d body=%v", code, out)
	}
	if out["request_body"].(map[string]any)["messages"].([]any)[0].(map[string]any)["content"] != "hello" || out["response_body"].(map[string]any)["text"] != "world" {
		t.Fatalf("captured bodies=%v", out)
	}
}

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
func (unreachableModelGW) Chat(context.Context, string, string, []modelgw.Message, modelgw.ChatOptions) (modelgw.Completion, error) {
	return modelgw.Completion{}, nil
}
func (unreachableModelGW) ChatStream(context.Context, string, string, []modelgw.Message, modelgw.ChatOptions, func(modelgw.StreamDelta) error) (modelgw.Completion, bool, error) {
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

// seriesFor requests the series on a pool whose session timezone is dbZone, proving the buckets
// do not depend on the database setting.
func seriesTotals(t *testing.T, ts, token, query string) []map[string]any {
	t.Helper()
	code, out := requestJSON(t, http.MethodGet, ts+"/admin/v1/activity/series?"+query, token, nil)
	if code != 200 {
		t.Fatalf("status=%d response=%v", code, out)
	}
	var rows []map[string]any
	for _, v := range out["data"].([]any) {
		rows = append(rows, v.(map[string]any))
	}
	return rows
}

func TestActivitySeriesIgnoresDatabaseTimezone(t *testing.T) {
	ctx := context.Background()
	for _, dbZone := range []string{"UTC", "Asia/Kolkata", "America/New_York"} {
		t.Run(dbZone, func(t *testing.T) {
			if _, err := apiTestStore.DB.Exec(ctx, `SET timezone TO '`+dbZone+`'`); err != nil {
				t.Fatal(err)
			}
			defer apiTestStore.DB.Exec(ctx, `RESET timezone`)
			ts, token := testServer(t)
			app := "app-" + randomID()
			if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, app); err != nil {
				t.Fatal(err)
			}
			// A far-past window keeps fixtures from colliding with other tests.
			from := time.Date(2001, 5, 6, 0, 0, 0, 0, time.UTC)
			to := from.Add(3 * time.Hour)
			insert := func(at time.Time) {
				if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,status) VALUES($1,'p','chat',$2,'succeeded')`, app, at); err != nil {
					t.Fatal(err)
				}
			}
			insert(from.Add(30 * time.Minute))
			insert(to) // exactly at the exclusive end: must not appear
			insert(to.Add(-time.Nanosecond))
			q := "bucket=hour&from=" + from.Format(time.RFC3339) + "&to=" + to.Format(time.RFC3339)
			rows := seriesTotals(t, ts.URL, token, q)
			if len(rows) != 3 {
				t.Fatalf("three UTC hours must give three buckets, got %d: %v", len(rows), rows)
			}
			if rows[0]["requests"].(float64) != 1 || rows[1]["requests"].(float64) != 0 || rows[2]["requests"].(float64) != 1 {
				t.Fatalf("totals=%v", rows)
			}
			// Pagination keeps the order and the exclusive end.
			page := seriesTotals(t, ts.URL, token, q+"&limit=1&offset=2")
			if len(page) != 1 || page[0]["requests"].(float64) != 1 {
				t.Fatalf("page=%v", page)
			}
		})
	}
}

func TestActivitySeriesExplicitTimezone(t *testing.T) {
	ts, token := testServer(t)
	ctx := context.Background()
	app := "app-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, app); err != nil {
		t.Fatal(err)
	}
	// 2002-03-10 is the US spring-forward day: the local day is 23 hours long.
	nyStart := time.Date(2002, 3, 10, 5, 0, 0, 0, time.UTC) // local midnight, UTC-5
	nyEnd := time.Date(2002, 3, 11, 4, 0, 0, 0, time.UTC)   // next local midnight, UTC-4
	for _, at := range []time.Time{nyStart, nyEnd.Add(-time.Second), nyEnd} {
		if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,status) VALUES($1,'p','chat',$2,'succeeded')`, app, at); err != nil {
			t.Fatal(err)
		}
	}
	q := "bucket=day&timezone=America/New_York&from=" + nyStart.Format(time.RFC3339) + "&to=" + nyEnd.Format(time.RFC3339)
	rows := seriesTotals(t, ts.URL, token, q)
	if len(rows) != 1 || rows[0]["requests"].(float64) != 2 {
		t.Fatalf("a 23-hour local day must be one bucket holding both requests before its end: %v", rows)
	}
	// Half-hour offset: IST hours start at :30 UTC.
	ist := time.Date(2003, 1, 1, 18, 30, 0, 0, time.UTC) // 00:00 IST on 2 January
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,status) VALUES($1,'p','chat',$2,'succeeded')`, app, ist.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows = seriesTotals(t, ts.URL, token, "bucket=hour&timezone=Asia/Kolkata&from="+ist.Format(time.RFC3339)+"&to="+ist.Add(2*time.Hour).Format(time.RFC3339))
	if len(rows) != 2 || rows[0]["requests"].(float64) != 1 {
		t.Fatalf("fractional offset buckets=%v", rows)
	}
	code, _ := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/activity/series?timezone=Not/AZone", token, nil)
	if code != 400 {
		t.Fatalf("invalid timezone status=%d", code)
	}
}
