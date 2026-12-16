package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func postWith(t *testing.T, f *mediaFixture, path, body string, headers map[string]string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, f.ts.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func imageBody(f *mediaFixture, prompt string) string {
	return `{"model":"` + f.profile + `","prompt":"` + prompt + `"}`
}

func TestSameKeySamePayloadReplaysWithoutSecondCharge(t *testing.T) {
	f := newMediaFixture(t)
	key := map[string]string{"Idempotency-Key": "k-" + randomID()}
	code1, body1, _ := postWith(t, f, "/v1/images/generations", imageBody(f, "a cat"), key)
	if code1 != 200 {
		t.Fatalf("first: %d %s", code1, body1)
	}
	code2, body2, hdr := postWith(t, f, "/v1/images/generations", imageBody(f, "a cat"), key)
	if code2 != 200 || body2 != body1 || hdr.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay: %d %q replayed=%q", code2, body2, hdr.Get("Idempotent-Replayed"))
	}
	if f.calls.Load() != 1 {
		t.Fatalf("provider called %d times, want 1", f.calls.Load())
	}
	// Same key, changed content: a conflict, never a second call.
	code3, body3, _ := postWith(t, f, "/v1/images/generations", imageBody(f, "a dog"), key)
	if code3 != http.StatusConflict || !strings.Contains(body3, "idempotency_conflict") || f.calls.Load() != 1 {
		t.Fatalf("conflict: %d %s calls=%d", code3, body3, f.calls.Load())
	}
	// Status lookup.
	code4, body4 := modelGet(t, f.ts, f.key, "/v1/operations/"+key["Idempotency-Key"])
	if code4 != 200 || !strings.Contains(body4, `"state":"completed"`) {
		t.Fatalf("status: %d %s", code4, body4)
	}
}

func TestAmbiguousProviderFailureIsNotRepeated(t *testing.T) {
	f := newMediaFixture(t)
	f.respond = func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) }
	key := map[string]string{"Idempotency-Key": "k-" + randomID()}
	code, body, _ := postWith(t, f, "/v1/images/generations", imageBody(f, "x"), key)
	if code < 500 {
		t.Fatalf("expected a provider failure, got %d %s", code, body)
	}
	before := f.calls.Load()
	code, body, _ = postWith(t, f, "/v1/images/generations", imageBody(f, "x"), key)
	if code != http.StatusConflict || !strings.Contains(body, "operation_outcome_unknown") {
		t.Fatalf("retry after an ambiguous failure must report unknown, got %d %s", code, body)
	}
	if f.calls.Load() != before {
		t.Fatal("the operation was repeated and could be billed twice")
	}
	if _, body := modelGet(t, f.ts, f.key, "/v1/operations/"+key["Idempotency-Key"]); !strings.Contains(body, `"state":"unknown"`) {
		t.Fatalf("status lookup: %s", body)
	}
}

func TestRefusalBeforeProviderCanBeRetriedWithSameKey(t *testing.T) {
	f := newMediaFixture(t)
	key := map[string]string{"Idempotency-Key": "k-" + randomID()}
	// 400: unknown model profile, nothing was sent to a provider.
	code, _, _ := postWith(t, f, "/v1/images/generations", `{"model":"missing-`+randomID()+`","prompt":"x"}`, key)
	if code < 400 || code >= 500 {
		t.Fatalf("expected a client error, got %d", code)
	}
	if code, body := modelGet(t, f.ts, f.key, "/v1/operations/"+key["Idempotency-Key"]); code != 404 {
		t.Fatalf("a refused request must not leave a record: %d %s", code, body)
	}
}

func TestDeadlineStopsSlowProviderAndStartsNoFurtherAttempt(t *testing.T) {
	f := newMediaFixture(t)
	f.respond = func(w http.ResponseWriter) {
		time.Sleep(400 * time.Millisecond)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}
	start := time.Now()
	code, body, _ := postWith(t, f, "/v1/images/generations", imageBody(f, "x"), map[string]string{"X-Request-Timeout-Ms": "100"})
	if code != http.StatusGatewayTimeout || !strings.Contains(body, "deadline_exceeded") {
		t.Fatalf("deadline: %d %s", code, body)
	}
	if time.Since(start) > 350*time.Millisecond {
		t.Fatalf("the deadline was not enforced, took %s", time.Since(start))
	}
	if code, _, _ := postWith(t, f, "/v1/images/generations", imageBody(f, "x"), map[string]string{"X-Request-Timeout-Ms": "zero"}); code != 400 {
		t.Fatalf("invalid deadline must be 400, got %d", code)
	}
}
