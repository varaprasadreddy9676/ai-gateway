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

func TestWebhookDeliversSignedTerminalEvent(t *testing.T) {
	type delivery struct {
		body    []byte
		headers http.Header
	}
	deliveries := make(chan delivery, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		deliveries <- delivery{body: body, headers: r.Header.Clone()}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	s := seed(t, 30)
	const secret = "integration-webhook-secret"
	key, err := secrets.LoadKey()
	if err != nil {
		t.Fatalf("master key: %v", err)
	}
	enc, err := secrets.Encrypt(key, s.app, []byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.Exec(context.Background(), `UPDATE applications SET webhook_url=$2, webhook_secret_enc=$3 WHERE id=$1`, s.app, srv.URL, enc); err != nil {
		t.Fatal(err)
	}
	startWorker(t)
	_, out := submit(t, s, "webhook delivery", "", 0)
	id := taskID(t, out)
	waitStatus(t, id, "succeeded", 10*time.Second)

	select {
	case d := <-deliveries:
		timestamp, err := strconv.ParseInt(d.headers.Get("X-Gateway-Timestamp"), 10, 64)
		if err != nil {
			t.Fatalf("timestamp header: %v", err)
		}
		if got, want := d.headers.Get("X-Gateway-Signature"), webhooks.Sign([]byte(secret), timestamp, d.body); got != want {
			t.Fatalf("signature = %q, want %q", got, want)
		}
		var payload webhooks.Payload
		if err := json.Unmarshal(d.body, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Event != "task.succeeded" || payload.TaskID != id || payload.Status != "succeeded" || payload.Result == nil {
			t.Fatalf("payload = %+v", payload)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("webhook was not delivered")
	}
}
