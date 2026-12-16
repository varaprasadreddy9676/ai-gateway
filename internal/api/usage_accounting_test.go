package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

type usageRow struct {
	Kind, Status, CostBasis string
	Units                   *int64
	Unit                    *string
	Logical                 *string
	Input                   *int64
}

func usageRowsFor(t *testing.T, profile string) []usageRow {
	t.Helper()
	rows, err := apiTestStore.DB.Query(context.Background(), `SELECT kind,status,cost_basis,units,unit,logical_request_id,input_tokens FROM requests WHERE profile=$1 ORDER BY id`, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []usageRow
	for rows.Next() {
		var v usageRow
		if err := rows.Scan(&v.Kind, &v.Status, &v.CostBasis, &v.Units, &v.Unit, &v.Logical, &v.Input); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func TestEmbeddingUsageIsRecordedAsEmbedding(t *testing.T) {
	backend := &fakeModelBackend{}
	backend.embed.Object = "list"
	backend.embed.Data = []modelgw.Embedding{{Object: "embedding", Index: 0, Vector: []float64{0.1, 0.2}}}
	backend.embed.Usage.PromptTokens = 10000
	backend.embed.Usage.TotalTokens = 10000
	f := newMediaFixtureBackend(t, backend)
	status, body := modelPost(t, f.ts, f.key, "/v1/embeddings", `{"model":"`+f.profile+`","input":"index me"}`)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, body)
	}
	rows := usageRowsFor(t, f.profile)
	if len(rows) != 1 || rows[0].Kind != "embedding" || rows[0].Status != "succeeded" {
		t.Fatalf("rows=%+v", rows)
	}
	if rows[0].Units == nil || *rows[0].Units != 10000 || rows[0].Unit == nil || *rows[0].Unit != "input_tokens" {
		t.Fatalf("embedding units not recorded: %+v", rows[0])
	}
	if rows[0].CostBasis != "unknown" {
		t.Fatalf("an unpriced embedding must be unknown, not zero: %s", rows[0].CostBasis)
	}
	if rows[0].Logical == nil || *rows[0].Logical == "" {
		t.Fatal("logical request id missing")
	}
}

func TestFailedEmbeddingKeepsKind(t *testing.T) {
	backend := &fakeModelBackend{}
	f := newMediaFixtureBackend(t, backend)
	backend.errorByAccount = nil
	status, _ := modelPost(t, f.ts, f.key, "/v1/embeddings", `{"model":"`+f.profile+`","input":""}`)
	_ = status
	for _, r := range usageRowsFor(t, f.profile) {
		if r.Kind != "embedding" {
			t.Fatalf("failed embedding recorded as %s", r.Kind)
		}
	}
}

func TestMediaUsageUnitsAndUnknownCost(t *testing.T) {
	f := newMediaFixture(t)
	if status, body := modelPost(t, f.ts, f.key, "/v1/images/generations", `{"model":"`+f.profile+`","prompt":"x","n":3}`); status != 200 {
		t.Fatalf("image status=%d %s", status, body)
	}
	if status, body := f.transcribe(t, []byte(strings.Repeat("a", 2048))); status != 200 {
		t.Fatalf("audio status=%d %s", status, body)
	}
	rows := usageRowsFor(t, f.profile)
	if len(rows) != 2 {
		t.Fatalf("rows=%+v", rows)
	}
	if rows[0].Kind != "image" || *rows[0].Units != 3 || *rows[0].Unit != "images" {
		t.Fatalf("image row=%+v", rows[0])
	}
	if rows[1].Kind != "audio" || *rows[1].Units != 2048 || *rows[1].Unit != "audio_bytes" {
		t.Fatalf("audio row=%+v", rows[1])
	}
	for _, r := range rows {
		if r.CostBasis != "unknown" {
			t.Fatalf("media cost must be unknown, got %s", r.CostBasis)
		}
	}
}

func TestDuplicateAttemptDeliveryIsIgnored(t *testing.T) {
	f := newMediaFixture(t)
	ctx := context.Background()
	insert := `INSERT INTO requests(application_id,profile,kind,account_id,started_at,status,logical_request_id) SELECT a.application_id,$1,'chat',a.account_id,'2004-01-01T00:00:00Z','succeeded','dup-logical-1' FROM application_accounts a JOIN profiles p ON p.name=$1 LIMIT 1 ON CONFLICT DO NOTHING`
	for i := 0; i < 2; i++ {
		if _, err := apiTestStore.DB.Exec(ctx, insert, f.profile); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT count(*) FROM requests WHERE logical_request_id='dup-logical-1'`).Scan(&n)
	if n > 1 {
		t.Fatalf("duplicate delivery produced %d rows", n)
	}
}

func TestApplicationPayloadRetentionPolicy(t *testing.T) {
	ts, token := testServer(t)
	ctx := context.Background()
	app, other := "ret-app-"+randomID(), "ret-other-"+randomID()
	for _, id := range []string{app, other} {
		if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, id); err != nil {
			t.Fatal(err)
		}
	}
	put := func(body map[string]any) int {
		body["name"] = app
		code, _ := requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+app, token, body)
		return code
	}
	t.Setenv("GW_PAYLOAD_RETENTION_MAX", "24h")
	if code := put(map[string]any{"payload_retention_seconds": 999999}); code != http.StatusBadRequest {
		t.Fatalf("a permissive app must not exceed the operator ceiling, got %d", code)
	}
	if code := put(map[string]any{"payload_retention_seconds": 3600}); code != http.StatusOK {
		t.Fatalf("valid retention status=%d", code)
	}
	var got, otherGot *int
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT payload_retention_seconds FROM applications WHERE id=$1`, app).Scan(&got)
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT payload_retention_seconds FROM applications WHERE id=$1`, other).Scan(&otherGot)
	if got == nil || *got != 3600 || otherGot != nil {
		t.Fatalf("policy must apply to its own application only: %v %v", got, otherGot)
	}
	var audits int
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE action='application.retention_update' AND resource_id=$1`, app).Scan(&audits)
	if audits != 1 {
		t.Fatalf("the policy change must be audited, found %d entries", audits)
	}
	if code := put(map[string]any{"payload_retention_seconds": -1}); code != http.StatusOK {
		t.Fatalf("clearing status=%d", code)
	}
	// Metadata-only applications cannot submit durable tasks.
	if code := put(map[string]any{"payload_retention_seconds": 0}); code != http.StatusOK {
		t.Fatalf("metadata-only status=%d", code)
	}
}

// A summarisation client limited to model-only execution must never reach an agent target,
// even when the model target is gone: no provider call and no task row.
func TestModelOnlyApplicationNeverFallsBackToAgent(t *testing.T) {
	backend := &fakeModelBackend{}
	f := newMediaFixtureBackend(t, backend)
	ctx := context.Background()
	var app string
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT application_id FROM app_keys WHERE prefix=$1`, f.key[:12]).Scan(&app)
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE applications SET execution_modes='model_only' WHERE id=$1`, app); err != nil {
		t.Fatal(err)
	}
	// Replace the model target with an agent (CLI) target on a profile the app can reach.
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE profile_targets SET engine='codex' WHERE profile_id=$1`, "p-"+f.profile); err != nil {
		t.Fatal(err)
	}
	account := "agent-acct-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO accounts(id,name,engine,auth_method,state_volume,health,max_concurrency) VALUES($1,$1,'codex','subscription',$1,'healthy',5)`, account); err != nil {
		t.Fatal(err)
	}
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO application_accounts(application_id,account_id) VALUES($1,$2)`, app, account); err != nil {
		t.Fatal(err)
	}
	var tasksBefore int
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE application_id=$1`, app).Scan(&tasksBefore)
	status, body := modelPost(t, f.ts, f.key, "/v1/chat/completions", `{"model":"`+f.profile+`","messages":[{"role":"user","content":"hi"}]}`)
	if status != http.StatusForbidden || !strings.Contains(body, "routing_policy_denied") {
		t.Fatalf("status=%d body=%s", status, body)
	}
	var tasksAfter int
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE application_id=$1`, app).Scan(&tasksAfter)
	if tasksAfter != tasksBefore || backend.chatCalls != 0 || f.calls.Load() != 0 {
		t.Fatalf("policy denial created work: tasks %d->%d, chat calls %d, provider calls %d", tasksBefore, tasksAfter, backend.chatCalls, f.calls.Load())
	}
	// Lifting the restriction restores the legacy mixed behaviour for this profile.
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE applications SET execution_modes='any' WHERE id=$1`, app); err != nil {
		t.Fatal(err)
	}
	if code, _ := modelPost(t, f.ts, f.key, "/v1/chat/completions", `{"model":"`+f.profile+`","messages":[{"role":"user","content":"hi"}]}`); code == http.StatusForbidden {
		t.Fatal("an unrestricted application must not be denied")
	}
}
