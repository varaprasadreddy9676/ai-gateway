package metrics

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMetricsExposeAndCardinalityGuard(t *testing.T) {
	c := New(nil)
	c.RecordHTTP("/v1/tasks", "POST", 202, 42*time.Millisecond)
	c.RecordTask("app-1", "p1", "codex", "succeeded", 3*time.Second)
	c.RecordProviderError("codex", "rate_limited")
	c.RecordTokens("app-1", "p1", "codex", 100, 50)
	c.RecordCost("app-1", "p1", "codex", 0.25)
	c.RecordWebhook("task.succeeded", "ok")

	for i := 0; i < 510; i++ {
		c.RecordTask(fmt.Sprintf("app-%d", i), "p1", "codex", "succeeded", time.Second)
	}

	srv := httptest.NewServer(c.Handler())
	defer srv.Close()

	res, err := http.Get(srv.URL + MetricsPath())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	bodyBytes, _ := io.ReadAll(res.Body)
	body := string(bodyBytes)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", res.StatusCode, body)
	}
	for _, metricName := range []string{
		"gw_http_requests_total",
		"gw_http_request_duration_seconds",
		"gw_tasks_total",
		"gw_task_duration_seconds",
		"gw_provider_errors_total",
		"gw_tokens_total",
		"gw_cost_usd_total",
		"gw_webhook_deliveries_total",
		`app="other"`,
	} {
		if !strings.Contains(body, metricName) {
			t.Fatalf("expected %q in metrics output", metricName)
		}
	}
}

func TestListenAddressDefaults(t *testing.T) {
	prev, had := os.LookupEnv("GW_METRICS_LISTEN")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("GW_METRICS_LISTEN", prev)
		} else {
			_ = os.Unsetenv("GW_METRICS_LISTEN")
		}
	})
	_ = os.Unsetenv("GW_METRICS_LISTEN")
	if got := ListenAddress(); got != "127.0.0.1:9090" {
		t.Fatalf("default listen=%q", got)
	}
	t.Setenv("GW_METRICS_LISTEN", "")
	if got := ListenAddress(); got != "" {
		t.Fatalf("empty listen should disable, got %q", got)
	}
}

func TestSchedulingLatencyMetrics(t *testing.T) {
	c := New(nil)
	c.ObserveQueueWait(2 * time.Second)
	c.ObserveStartup(time.Second, "")
	c.ObserveStartup(3*time.Second, "image_pull")
	rr := httptest.NewRecorder()
	c.Handler().ServeHTTP(rr, httptest.NewRequest("GET", "/metrics", nil))
	body := rr.Body.String()
	for _, want := range []string{"gw_task_queue_wait_seconds_count 1", `gw_runner_startup_seconds_count{cold_reason="none"} 1`, `gw_runner_startup_seconds_count{cold_reason="image_pull"} 1`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}
