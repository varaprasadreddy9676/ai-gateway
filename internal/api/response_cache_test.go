package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func cachePost(t *testing.T, f *mediaFixture, ctx context.Context, body string, headers map[string]string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "POST", f.ts.URL+"/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func cacheFixture(t *testing.T, delay time.Duration) (*mediaFixture, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	backend := &fakeModelBackend{}
	backend.chatFn = func([]modelgw.Message) (modelgw.Completion, error) {
		calls.Add(1)
		time.Sleep(delay)
		return modelgw.Completion{Content: "answer", FinishReason: "stop", Usage: modelgw.Usage{InputTokens: in64(100), OutputTokens: in64(20)}}, nil
	}
	return newMediaFixtureBackend(t, backend), &calls
}

func enableCache(t *testing.T, f *mediaFixture) {
	t.Helper()
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE applications SET response_cache_ttl_seconds=600 WHERE id=(SELECT application_id FROM app_keys WHERE prefix=$1)`, f.key[:12]); err != nil {
		t.Fatal(err)
	}
}

func chatJSON(f *mediaFixture, extra string) string {
	return `{"model":"` + f.profile + `","temperature":0,"messages":[{"role":"user","content":"What is 2+2?"}]` + extra + `}`
}

func TestResponseCacheIsOffByDefault(t *testing.T) {
	f, calls := cacheFixture(t, 0)
	for i := 0; i < 2; i++ {
		if status, h, _ := cachePost(t, f, context.Background(), chatJSON(f, ""), nil); status != 200 || h.Get("X-Gateway-Cache") != "" {
			t.Fatalf("%d %v", status, h)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestResponseCacheReuseAndEveryIdentityChangeMisses(t *testing.T) {
	f, calls := cacheFixture(t, 0)
	enableCache(t, f)
	ctx := context.Background()
	status, h, first := cachePost(t, f, ctx, chatJSON(f, ""), nil)
	if status != 200 || h.Get("X-Gateway-Cache") != "miss" {
		t.Fatalf("first %d %v", status, h)
	}
	// Equivalent request with keys in another order reuses the result.
	reordered := `{"messages":[{"content":"What is 2+2?","role":"user"}],"temperature":0,"model":"` + f.profile + `"}`
	status, h, second := cachePost(t, f, ctx, reordered, nil)
	if status != 200 || h.Get("X-Gateway-Cache") != "hit" || second != first || calls.Load() != 1 {
		t.Fatalf("equivalent request: %d %v calls=%d", status, h, calls.Load())
	}
	// Cached usage is reported as an estimate of saved tokens, distinct from provider cache counters.
	var units int64
	var unit string
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT units,unit FROM requests WHERE kind='cache_hit' ORDER BY id DESC LIMIT 1`).Scan(&units, &unit)
	if units != 120 || unit != "saved_tokens" {
		t.Fatalf("hit usage %d %s", units, unit)
	}
	var cachedRead int64
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT COALESCE(sum(cached_read_tokens),0) FROM requests WHERE kind='cache_hit'`).Scan(&cachedRead)
	if cachedRead != 0 {
		t.Fatal("a response-cache hit must not be counted as a provider prompt-cache read")
	}
	before := calls.Load()
	misses := map[string]struct {
		body    string
		headers map[string]string
	}{
		"other scope":      {chatJSON(f, ""), map[string]string{"X-Cache-Scope": "tenant-b"}},
		"context version":  {chatJSON(f, ""), map[string]string{"X-Cache-Context-Version": "corpus-v2"}},
		"other schema":     {chatJSON(f, `,"response_format":{"type":"json_object"}`), nil},
		"other parameters": {chatJSON(f, `,"max_tokens":50`), nil},
		"other message":    {strings.Replace(chatJSON(f, ""), "2+2", "3+3", 1), nil},
	}
	for name, c := range misses {
		if _, h, _ := cachePost(t, f, ctx, c.body, c.headers); h.Get("X-Gateway-Cache") != "miss" {
			t.Errorf("%s was served from the cache", name)
		}
	}
	// A profile change (new revision) misses.
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE profiles SET timeout_s=timeout_s+1 WHERE name=$1`, f.profile); err != nil {
		t.Fatal(err)
	}
	if _, h, _ := cachePost(t, f, ctx, chatJSON(f, ""), nil); h.Get("X-Gateway-Cache") != "miss" {
		t.Error("a changed profile revision reused a result")
	}
	// Ineligible requests bypass the cache entirely.
	for name, body := range map[string]string{
		"non-deterministic": `{"model":"` + f.profile + `","messages":[{"role":"user","content":"x"}]}`,
		"tools":             chatJSON(f, `,"tools":[{"type":"function","function":{"name":"f","parameters":{}}}]`),
	} {
		if _, h, _ := cachePost(t, f, ctx, body, nil); h.Get("X-Gateway-Cache") != "" {
			t.Errorf("%s went through the cache", name)
		}
	}
	if calls.Load() == before {
		t.Fatal("expected provider calls for misses")
	}
}

func TestResponseCachePurgeExpiryAndFailuresAreNotCached(t *testing.T) {
	f, calls := cacheFixture(t, 0)
	enableCache(t, f)
	ctx := context.Background()
	cachePost(t, f, ctx, chatJSON(f, ""), nil)
	if status, body := modelDelete(t, f.ts, f.key, "/v1/cache"); status != 200 || !strings.Contains(body, `"purged":1`) {
		t.Fatalf("purge %d %s", status, body)
	}
	if _, h, _ := cachePost(t, f, ctx, chatJSON(f, ""), nil); h.Get("X-Gateway-Cache") != "miss" {
		t.Fatal("purged entry was served")
	}
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE response_cache SET expires_at=now()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if _, h, _ := cachePost(t, f, ctx, chatJSON(f, ""), nil); h.Get("X-Gateway-Cache") != "miss" {
		t.Fatal("expired entry was served")
	}
	// Disabling the cache removes stored responses.
	_, _ = apiTestStore.DB.Exec(ctx, `UPDATE applications SET response_cache_ttl_seconds=0`)
	if _, h, _ := cachePost(t, f, ctx, chatJSON(f, ""), nil); h.Get("X-Gateway-Cache") != "" {
		t.Fatal("cache used while disabled")
	}
	_ = calls
	// Failures are never stored.
	var n atomic.Int64
	be := &fakeModelBackend{}
	be.chatFn = func([]modelgw.Message) (modelgw.Completion, error) {
		if n.Add(1) == 1 {
			return modelgw.Completion{}, &modelgw.HTTPError{StatusCode: 400, Message: "bad"}
		}
		return modelgw.Completion{Content: "ok", FinishReason: "stop"}, nil
	}
	f3 := newMediaFixtureBackend(t, be)
	enableCache(t, f3)
	if status, _, _ := cachePost(t, f3, ctx, chatJSON(f3, ""), nil); status == 200 {
		t.Fatal("expected failure")
	}
	if status, h, _ := cachePost(t, f3, ctx, chatJSON(f3, ""), nil); status != 200 || h.Get("X-Gateway-Cache") != "miss" {
		t.Fatalf("after a failure: %d %v", status, h)
	}
}

func TestResponseCacheConcurrentMissesShareOneExecutionAndCancelledWaiterIsHarmless(t *testing.T) {
	f, calls := cacheFixture(t, 300*time.Millisecond)
	enableCache(t, f)
	var wg sync.WaitGroup
	results := make([]string, 6)
	cancelled, cancel := context.WithCancel(context.Background())
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx := context.Background()
			if i == 3 {
				ctx = cancelled
			}
			status, h, _ := cachePost(t, f, ctx, chatJSON(f, ""), nil)
			results[i] = h.Get("X-Gateway-Cache")
			if i != 3 && status != 200 {
				t.Errorf("waiter %d got %d", i, status)
			}
		}(i)
	}
	time.Sleep(100 * time.Millisecond)
	cancel() // one waiter leaves while the leader is still running
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("a burst of identical requests ran %d provider calls", calls.Load())
	}
}
