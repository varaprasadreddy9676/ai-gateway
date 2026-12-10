package api

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestProfileUsageAggregatesAndFilters(t *testing.T) {
	ts, admin := testServer(t)
	ctx := context.Background()
	app := "profile-usage-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,'Profile Usage')`, app); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	insert := func(profile, engine string, started time.Time, duration int64, status string, input, output, cached int64, cost float64) {
		t.Helper()
		if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,engine,started_at,duration_ms,status,input_tokens,output_tokens,cached_read_tokens,cost_usd)
			VALUES($1,$2,'chat',$3,$4,$5,$6,$7,$8,$9,$10)`, app, profile, engine, started, duration, status, input, output, cached, cost); err != nil {
			t.Fatal(err)
		}
	}
	insert("rag-answer", "openai", now.Add(-time.Hour), 40, "succeeded", 100, 50, 30, 0.5)
	insert("rag-answer", "openai", now.Add(-50*time.Minute), 60, "failed", 200, 100, 20, 1.5)
	insert("rag-rewrite", "openai", now.Add(-45*time.Minute), 10, "succeeded", 10, 5, 0, 0.1)
	insert("rag-answer", "codex", now.Add(-40*time.Minute), 999, "succeeded", 0, 0, 0, 0)
	insert("rag-answer", "openai", now.Add(-8*24*time.Hour), 999, "succeeded", 0, 0, 0, 0)

	from := now.Add(-2 * time.Hour).Format(time.RFC3339)
	to := now.Add(time.Minute).Format(time.RFC3339)
	query := url.Values{"from": {from}, "to": {to}, "application": {app}, "engine": {"openai"}}
	status, out := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/usage/profiles?"+query.Encode(), admin, nil)
	if status != http.StatusOK {
		t.Fatalf("profile usage status=%d body=%v", status, out)
	}
	profiles, _ := out["profiles"].([]any)
	if len(profiles) != 2 {
		t.Fatalf("profiles = %v", profiles)
	}
	answer := profiles[0].(map[string]any)
	if answer["profile"] != "rag-answer" || answer["requests"] != float64(2) || answer["failures"] != float64(1) {
		t.Fatalf("answer profile = %v", answer)
	}
	if answer["success_rate"] != float64(0.5) || answer["avg_duration_ms"] != float64(50) ||
		answer["p50_duration_ms"] != float64(50) || answer["p95_duration_ms"] != float64(59) {
		t.Fatalf("answer timings = %v", answer)
	}
	if answer["input_tokens"] != float64(300) || answer["output_tokens"] != float64(150) ||
		answer["cached_read_tokens"] != float64(50) || answer["cost_usd"] != float64(2) {
		t.Fatalf("answer totals = %v", answer)
	}

	status, list := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/requests?profile=rag-answer&engine=openai&from="+url.QueryEscape(from)+"&to="+url.QueryEscape(to)+"&application="+app, admin, nil)
	if status != http.StatusOK || len(list["data"].([]any)) != 2 {
		t.Fatalf("requests by profile status=%d body=%v", status, list)
	}
	status, summary := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/usage?profile=rag-answer&engine=openai&from="+url.QueryEscape(from)+"&to="+url.QueryEscape(to)+"&application="+app, admin, nil)
	if status != http.StatusOK || summary["requests"] != float64(2) || summary["cached_read_tokens"] != float64(50) {
		t.Fatalf("usage by profile status=%d body=%v", status, summary)
	}
}
