package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func chatWithCorrelation(t *testing.T, f *mediaFixture, corr string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", f.ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"`+f.profile+`","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", "application/json")
	if corr != "" {
		req.Header.Set("X-Correlation-ID", corr)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestCorrelationAggregatesIndependentCallsWithoutDeduplicating(t *testing.T) {
	backend := &fakeModelBackend{chat: modelgw.Completion{Content: "ok", FinishReason: "stop", Usage: modelgw.Usage{InputTokens: in64(10), OutputTokens: in64(5)}}}
	f := newMediaFixtureBackend(t, backend)
	corr := "wf-" + randomID()[:8]
	for i := 0; i < 3; i++ { // three distinct logical requests share one id; none may be deduplicated
		if s := chatWithCorrelation(t, f, corr); s != 200 {
			t.Fatalf("call %d: %d", i, s)
		}
	}
	status, body := modelGet(t, f.ts, f.key, "/v1/correlations/"+corr)
	if status != 200 || jsonField(t, body, "requests") != float64(3) || jsonField(t, body, "attempts") != float64(3) || jsonField(t, body, "workflows") != float64(1) || jsonField(t, body, "input_tokens") != float64(30) {
		t.Fatalf("aggregate: %d %s", status, body)
	}
	if strings.Contains(body, "hi") && strings.Contains(body, "messages") {
		t.Fatalf("aggregate leaked content: %s", body)
	}
}

func TestCorrelationIsApplicationScopedAndValidated(t *testing.T) {
	backend := &fakeModelBackend{chat: modelgw.Completion{Content: "ok", FinishReason: "stop"}}
	f := newMediaFixtureBackend(t, backend)
	corr := "shared-" + randomID()[:8]
	if s := chatWithCorrelation(t, f, corr); s != 200 {
		t.Fatal(s)
	}
	other, otherKey := "corr-other-"+randomID(), "gwk_"+strings.Repeat("7", 32)
	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, other); err != nil {
		t.Fatal(err)
	}
	insertKey(t, other, otherKey)
	if status, _ := modelGet(t, f.ts, otherKey, "/v1/correlations/"+corr); status != 404 {
		t.Fatalf("another application must not see the records, got %d", status)
	}
	for _, bad := range []string{"has space", "semi;colon", strings.Repeat("a", 129), "new\x01line"} {
		if s := chatWithCorrelation(t, f, bad); s != 400 {
			t.Errorf("%q accepted with %d", bad, s)
		}
	}
	if status, _ := modelGet(t, f.ts, f.key, "/v1/correlations/has%20space"); status != 400 {
		t.Fatalf("lookup with an invalid id: %d", status)
	}
}
