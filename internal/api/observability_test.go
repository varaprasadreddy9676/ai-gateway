package api

import (
	"context"
	"net/http"
	"testing"
)

func TestObservabilityEndpointsAndMetricsIsolation(t *testing.T) {
	ts, admin := testServer(t)
	defer ts.Close()

	// Public listener must NEVER expose /metrics.
	res, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for /metrics on public listener, got %d", res.StatusCode)
	}

	// Empty window summary/series/breakdown.
	code, sum := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/observability/summary?window=1h", admin, nil)
	if code != http.StatusOK || sum["window"] != "1h" {
		t.Fatalf("empty summary code=%d body=%v", code, sum)
	}

	// Seed a request and task row and verify aggregates.
	var appID string
	_ = apiTestStore.DB.QueryRow(context.Background(),
		`INSERT INTO applications(id, name) VALUES($1, $2) RETURNING id`,
		"obs-app-"+randomID(), "obs-app").Scan(&appID)
	if _, err := apiTestStore.DB.Exec(context.Background(),
		`INSERT INTO requests(application_id, profile, kind, engine, model, started_at, duration_ms, status, input_tokens, output_tokens, cost_usd)
		 VALUES($1, 'obs-prof', 'chat', 'codex', 'gpt-5', now() - interval '5 minutes', 120, 'succeeded', 100, 40, 0.5)`,
		appID); err != nil {
		t.Fatal(err)
	}

	code, sum = requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/observability/summary?window=1h", admin, nil)
	if code != http.StatusOK {
		t.Fatalf("summary code=%d", code)
	}
	reqs := sum["requests"].(map[string]any)
	if reqs["total"].(float64) < 1 {
		t.Fatalf("expected >= 1 request in summary, got %v", sum)
	}

	code, ser := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/observability/series?metric=requests&window=1h&step=60", admin, nil)
	if code != http.StatusOK || len(ser["points"].([]any)) == 0 {
		t.Fatalf("series code=%d body=%v", code, ser)
	}

	code, brk := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/observability/breakdown?window=1h&group_by=app", admin, nil)
	if code != http.StatusOK || len(brk["items"].([]any)) == 0 {
		t.Fatalf("breakdown code=%d body=%v", code, brk)
	}

	// Invalid filters return 400 invalid_filter.
	code, _ = requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/observability/summary?window=99y", admin, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad window, got %d", code)
	}
	code, _ = requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/observability/series?metric=bogus", admin, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad metric, got %d", code)
	}
	code, _ = requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/observability/breakdown?group_by=bogus", admin, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad group_by, got %d", code)
	}

	// Logs task_id and request_id filters.
	_, _ = apiTestStore.DB.Exec(context.Background(),
		`INSERT INTO log_events(at, level, service, message, attrs)
		 VALUES(now(), 'warn', 'gateway', 'traceable log line', '{"task_id":"task-obs-1","request_id":"req-obs-1"}'::jsonb)`)
	code, logRes := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/logs?task_id=task-obs-1&request_id=req-obs-1", admin, nil)
	if code != http.StatusOK || len(logRes["logs"].([]any)) != 1 {
		t.Fatalf("expected 1 filtered log, got code=%d body=%v", code, logRes)
	}
}
