package tasks_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
	"github.com/varaprasadreddy9676/ai-gateway/internal/webhooks"
)

func TestSubmitRejectedWhenBudgetExhausted(t *testing.T) {
	s := seed(t, 30)
	ctx := context.Background()
	if _, err := testDB.Exec(ctx, `UPDATE applications SET budget_usd=1 WHERE id=$1`, s.app); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,duration_ms,status,cost_usd) VALUES($1,'p','chat',now(),1,'succeeded',2)`, s.app); err != nil {
		t.Fatal(err)
	}
	status, out := submit(t, s, "must be blocked", "", 0)
	if status != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429: %v", status, out)
	}
	errObj, _ := out["error"].(map[string]any)
	if errObj["type"] != "budget_exceeded" {
		t.Fatalf("error = %v", errObj)
	}
	details, _ := errObj["details"].(map[string]any)
	if details["budget_usd"] != float64(1) || details["spent_usd"] != float64(2) {
		t.Fatalf("details = %v", details)
	}
}

func TestBudgetAlertDeliveredOncePerMonth(t *testing.T) {
	type delivery struct {
		body    []byte
		headers http.Header
	}
	deliveries := make(chan delivery, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		deliveries <- delivery{body: body, headers: r.Header.Clone()}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	s := seed(t, 30)
	ctx := context.Background()
	const secret = "budget-alert-secret"
	key, err := secrets.LoadKey()
	if err != nil {
		t.Fatalf("master key: %v", err)
	}
	enc, err := secrets.Encrypt(key, s.app, []byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `UPDATE applications SET budget_usd=10, budget_alert_pct=50, webhook_url=$2, webhook_secret_enc=$3 WHERE id=$1`, s.app, srv.URL, enc); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,started_at,duration_ms,status,cost_usd) VALUES($1,'p','chat',now(),1,'succeeded',6)`, s.app); err != nil {
		t.Fatal(err)
	}
	startWorker(t)

	if status, out := submit(t, s, "trigger the alert", "", 0); status != http.StatusAccepted {
		t.Fatalf("submit status=%d out=%v", status, out)
	}
	var alert delivery
	for alert.body == nil {
		select {
		case d := <-deliveries:
			if d.headers.Get("X-Gateway-Event") != "budget.alert" {
				continue // the task's own task.succeeded webhook may arrive first
			}
			alert = d
		case <-time.After(10 * time.Second):
			t.Fatal("budget alert was not delivered")
		}
	}
	if got := alert.headers.Get("X-Gateway-Event"); got != "budget.alert" {
		t.Fatalf("event header = %q", got)
	}
	timestamp, err := strconv.ParseInt(alert.headers.Get("X-Gateway-Timestamp"), 10, 64)
	if err != nil {
		t.Fatalf("timestamp: %v", err)
	}
	if got, want := alert.headers.Get("X-Gateway-Signature"), webhooks.Sign([]byte(secret), timestamp, alert.body); got != want {
		t.Fatalf("signature = %q, want %q", got, want)
	}
	var payload map[string]any
	if err := json.Unmarshal(alert.body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["event"] != "budget.alert" || payload["application_id"] != s.app || payload["spent_usd"] != float64(6) || payload["budget_usd"] != float64(10) {
		t.Fatalf("payload = %v", payload)
	}

	// A second submission in the same month must not alert again.
	if status, out := submit(t, s, "no duplicate alert", "", 0); status != http.StatusAccepted {
		t.Fatalf("second submit status=%d out=%v", status, out)
	}
	deadline := time.After(1500 * time.Millisecond)
	for {
		select {
		case extra := <-deliveries:
			if extra.headers.Get("X-Gateway-Event") == "budget.alert" {
				t.Fatalf("duplicate budget alert delivered: %s", extra.body)
			}
		case <-deadline:
			return
		}
	}
}
