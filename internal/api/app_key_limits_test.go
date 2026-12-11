package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func TestAppKeyRateLimitAdmin(t *testing.T) {
	ts, admin := testServer(t)
	base := ts.URL
	status, app := requestJSON(t, http.MethodPost, base+"/admin/v1/applications", admin, map[string]any{"name": "key-limits-" + randomID()})
	if status != http.StatusCreated {
		t.Fatalf("create app status=%d body=%v", status, app)
	}
	appID := app["id"].(string)
	status, key := requestJSON(t, http.MethodPost, base+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{"rate_limit_per_minute": 5})
	if status != http.StatusCreated || key["rate_limit_per_minute"] != float64(5) {
		t.Fatalf("create key status=%d body=%v", status, key)
	}
	status, list := requestArray(t, base+"/admin/v1/applications/"+appID+"/keys", admin)
	if status != http.StatusOK || len(list) == 0 {
		t.Fatalf("list keys status=%d body=%v", status, list)
	}
	first, _ := list[0].(map[string]any)
	if first["id"] != key["id"] || first["rate_limit_per_minute"] != float64(5) {
		t.Fatalf("listed key = %v", first)
	}
	status, patched := requestJSON(t, http.MethodPatch, base+"/admin/v1/keys/"+key["id"].(string), admin, map[string]any{"rate_limit_per_minute": 0})
	if status != http.StatusOK || patched["rate_limit_per_minute"] != float64(0) {
		t.Fatalf("patch status=%d body=%v", status, patched)
	}
	status, _ = requestJSON(t, http.MethodPatch, base+"/admin/v1/keys/missing", admin, map[string]any{"rate_limit_per_minute": 1})
	if status != http.StatusNotFound {
		t.Fatalf("missing key patch status=%d", status)
	}
	status, _ = requestJSON(t, http.MethodPost, base+"/admin/v1/applications/"+appID+"/keys", admin, map[string]any{"rate_limit_per_minute": -1})
	if status != http.StatusBadRequest {
		t.Fatalf("negative limit status=%d", status)
	}
}

func TestChatKeyRateLimit(t *testing.T) {
	backend := &fakeModelBackend{chat: modelgw.Completion{Content: "ok"}}
	ts, _ := testServerWithModelGW(t, backend)
	profile := "rate-" + randomID()
	key := seedModelRoute(t, profile, "openai_compatible")
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE app_keys SET rate_limit_per_minute=2 WHERE prefix=$1`, key[:12]); err != nil {
		t.Fatal(err)
	}
	body := `{"model":"` + profile + `","messages":[{"role":"user","content":"hello"}]}`
	for i := 0; i < 2; i++ {
		status, out := modelPost(t, ts, key, "/v1/chat/completions", body)
		if status != http.StatusOK {
			t.Fatalf("request %d status=%d body=%s", i+1, status, out)
		}
	}
	status, out := modelPost(t, ts, key, "/v1/chat/completions", body)
	if status != http.StatusTooManyRequests || !strings.Contains(out, "rate_limited") || !strings.Contains(out, "application key rate limit exceeded") {
		t.Fatalf("third request status=%d body=%s", status, out)
	}
	if backend.chatCalls != 2 {
		t.Fatalf("model called %d times", backend.chatCalls)
	}
}
