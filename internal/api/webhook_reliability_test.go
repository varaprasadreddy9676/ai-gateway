package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/secrets"
	"github.com/varaprasadreddy9676/ai-gateway/internal/webhooks"
)

func TestWebhookReliabilityLedgerRetriesAndSecretRotation(t *testing.T) {
	if apiTestStore == nil {
		t.Skip("postgres test store unavailable")
	}
	setTestMasterKey(t)
	t.Setenv("GW_WEBHOOK_ALLOW_PRIVATE", "true")
	t.Setenv("GW_WEBHOOK_RETRY_MAX", "2")
	t.Setenv("GW_WEBHOOK_TIMEOUT_MS", "200")
	ts, admin := testServer(t)
	ctx := t.Context()
	key, err := secrets.LoadKey()
	if err != nil {
		t.Fatal(err)
	}

	var mode atomic.Int32 // 0=200, 1=500, 2=400, 3=timeout
	var receivedCount atomic.Int32
	// The handler can still be running after a delivery times out, so guard what it records.
	var mu sync.Mutex
	var lastHeaders http.Header
	var lastBody []byte

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedCount.Add(1)
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		lastHeaders, lastBody = r.Header.Clone(), body
		mu.Unlock()
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("accepted"))
		case 1:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("upstream down Bearer secret-leak-abc"))
		case 2:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("bad schema"))
		case 3:
			time.Sleep(400 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer receiver.Close()

	st, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{"name": "wh-app"})
	if st != 201 {
		t.Fatalf("create app status=%d", st)
	}
	appID := app["id"].(string)

	const initialSecret = "whsec_initial_secret_12345"
	st, _ = requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID+"/webhook", admin, map[string]any{
		"url":    receiver.URL,
		"secret": initialSecret,
	})
	if st != 200 {
		t.Fatalf("set webhook status=%d", st)
	}

	// 1. 2xx delivered + idempotency
	body1 := []byte(`{"event":"task.succeeded","task_id":"t1"}`)
	d1, status1, err := webhooks.EnsureDelivery(ctx, apiTestStore.DB, appID, "task.succeeded", "t1", body1)
	if err != nil || status1 != webhooks.StatusPending {
		t.Fatalf("EnsureDelivery failed: id=%d st=%s err=%v", d1, status1, err)
	}
	if err := webhooks.ExecuteDeliveryByID(ctx, apiTestStore.DB, key, receiver.Client(), d1, nil); err != nil {
		t.Fatalf("ExecuteDeliveryByID failed: %v", err)
	}
	d1Dup, statusDup, err := webhooks.EnsureDelivery(ctx, apiTestStore.DB, appID, "task.succeeded", "t1", body1)
	if err != nil || d1Dup != d1 || statusDup != webhooks.StatusDelivered {
		t.Fatalf("expected idempotent duplicate delivered row, got id=%d st=%s err=%v", d1Dup, statusDup, err)
	}
	if receivedCount.Load() != 1 {
		t.Fatalf("expected 1 webhook delivery, got %d", receivedCount.Load())
	}

	// 2. 5xx retries with backoff, then dead at RetryMax=2
	mode.Store(1)
	body2 := []byte(`{"event":"task.failed","task_id":"t2"}`)
	d2, _, err := webhooks.EnsureDelivery(ctx, apiTestStore.DB, appID, "task.failed", "t2", body2)
	if err != nil {
		t.Fatal(err)
	}
	if err := webhooks.ExecuteDeliveryByID(ctx, apiTestStore.DB, key, receiver.Client(), d2, nil); err == nil {
		t.Fatal("expected retry error on first 500")
	}
	row2, err := webhooks.GetDelivery(ctx, apiTestStore.DB, appID, d2)
	if err != nil || row2.Status != webhooks.StatusRetry || strings.Contains(row2.ResponseSnippet, "secret-leak-abc") {
		t.Fatalf("expected retry with redacted snippet, got %+v", row2)
	}
	if err := webhooks.ExecuteDeliveryByID(ctx, apiTestStore.DB, key, receiver.Client(), d2, nil); err == nil {
		t.Fatal("expected dead error on second 500")
	}
	row2, _ = webhooks.GetDelivery(ctx, apiTestStore.DB, appID, d2)
	if row2.Status != webhooks.StatusDead {
		t.Fatalf("expected dead after RetryMax, got %+v", row2)
	}

	// 3. 4xx dies immediately on first attempt
	mode.Store(2)
	d3, _, _ := webhooks.EnsureDelivery(ctx, apiTestStore.DB, appID, "task.failed", "t3", []byte(`{"event":"task.failed","task_id":"t3"}`))
	_ = webhooks.ExecuteDeliveryByID(ctx, apiTestStore.DB, key, receiver.Client(), d3, nil)
	row3, _ := webhooks.GetDelivery(ctx, apiTestStore.DB, appID, d3)
	if row3.Status != webhooks.StatusDead || row3.Attempts != 1 {
		t.Fatalf("expected immediate dead on 400 after 1 attempt, got %+v", row3)
	}

	// 4. Timeout sets retry
	mode.Store(3)
	d4, _, _ := webhooks.EnsureDelivery(ctx, apiTestStore.DB, appID, "budget.alert", "", []byte(`{"event":"budget.alert"}`))
	_ = webhooks.ExecuteDeliveryByID(ctx, apiTestStore.DB, key, nil, d4, nil)
	row4, _ := webhooks.GetDelivery(ctx, apiTestStore.DB, appID, d4)
	if row4.Status != webhooks.StatusRetry {
		t.Fatalf("expected retry status on timeout, got %+v", row4)
	}

	// 5. Rotate secret -> sends BOTH primary new signature & secondary old signature during overlap
	st, rot := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications/"+appID+"/webhooks/rotate-secret", admin, map[string]any{})
	if st != 200 || rot["key_id"] != "k2" || rot["prev_key_id"] != "k1" || rot["secret"] == "" {
		t.Fatalf("rotate secret failed: status=%d body=%v", st, rot)
	}
	newSecret := rot["secret"].(string)

	// Audit log MUST NOT leak rotated secret
	st, aud := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/audit?action=application.webhook.rotate_secret", admin, nil)
	audRaw, _ := json.Marshal(aud)
	if st != 200 || strings.Contains(string(audRaw), newSecret) {
		t.Fatalf("audit leaked secret or failed: status=%d body=%s", st, string(audRaw))
	}

	// 6. Manual retry on dead delivery + verify overlap dual-key signatures
	mode.Store(0)
	st, retried := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications/"+appID+"/webhooks/deliveries/"+jsonNumberString(d3)+"/retry", admin, map[string]any{})
	if st != http.StatusAccepted || retried["status"] != webhooks.StatusPending {
		t.Fatalf("manual retry status=%d body=%v", st, retried)
	}
	if err := webhooks.ExecuteDeliveryByID(ctx, apiTestStore.DB, key, receiver.Client(), d3, nil); err != nil {
		t.Fatalf("re-delivery after retry failed: %v", err)
	}
	mu.Lock()
	tsHeader := lastHeaders.Get("X-Gateway-Timestamp")
	var tsUnix int64
	_, _ = json.Marshal(tsHeader)
	if tsHeader == "" || lastHeaders.Get("X-Gateway-Key-Id") != "k2" {
		t.Fatalf("expected X-Gateway-Key-Id=k2, got %v", lastHeaders)
	}
	_ = tsUnix
	var parsedTS int64
	for _, ch := range tsHeader {
		parsedTS = parsedTS*10 + int64(ch-'0')
	}
	if !webhooks.VerifySignature(lastHeaders.Get("X-Gateway-Signature"), []byte(newSecret), parsedTS, lastBody) {
		t.Fatal("primary signature invalid after rotation")
	}
	if !webhooks.VerifySignature(lastHeaders.Get("X-Gateway-Signature-Secondary"), []byte(initialSecret), parsedTS, lastBody) {
		t.Fatal("secondary overlap signature invalid during rotation window")
	}
	mu.Unlock()

	// 7. Health and list endpoints
	st, health := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/applications/"+appID+"/webhooks/health", admin, nil)
	if st != 200 || health["delivered"] != float64(2) || health["dead"] != float64(1) {
		t.Fatalf("unexpected webhook health status=%d body=%v", st, health)
	}
	st, list := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/applications/"+appID+"/webhooks/deliveries?status=dead", admin, nil)
	if st != 200 || len(list["items"].([]any)) != 1 {
		t.Fatalf("unexpected filtered deliveries status=%d body=%v", st, list)
	}
}

func jsonNumberString(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
