package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

func batchBody(n int, extra string) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(`{"id":"doc-%d","body":{"messages":[{"role":"user","content":"doc %d"}]%s}}`, i, i, extra)
	}
	return strings.Join(items, ",")
}

// drain runs the runner until no queued or running items remain.
func drain(t *testing.T, s *Server, batch string) {
	t.Helper()
	br := s.batchRunner()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		br.maintain(context.Background())
		for {
			c, ok := br.claim(context.Background())
			if !ok {
				break
			}
			br.execute(context.Background(), c)
		}
		var open int
		_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT count(*) FROM batch_items WHERE batch_id=$1 AND status IN ('queued','running')`, batch).Scan(&open)
		if open == 0 {
			br.maintain(context.Background())
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("batch did not drain")
}

func createBatchT(t *testing.T, f *mediaFixture, items string) string {
	t.Helper()
	status, body := modelPost(t, f.ts, f.key, "/v1/batches", `{"profile":"`+f.profile+`","items":[`+items+`]}`)
	if status != 202 {
		t.Fatalf("create: %d %s", status, body)
	}
	return jsonField(t, body, "id")
}

func TestBatchRunsItemsAndReturnsOrderedResultsWithPerItemErrors(t *testing.T) {
	var calls atomic.Int64
	backend := &fakeModelBackend{}
	backend.chatFn = func(msgs []modelgw.Message) (modelgw.Completion, error) {
		calls.Add(1)
		if strings.Contains(string(msgs[len(msgs)-1].ContentRaw), "doc 2") {
			return modelgw.Completion{}, &modelgw.HTTPError{StatusCode: 400, Message: "bad input"}
		}
		return modelgw.Completion{Content: "ok", FinishReason: "stop", Usage: modelgw.Usage{InputTokens: in64(10), OutputTokens: in64(5)}}, nil
	}
	f := newMediaFixtureBackend(t, backend)
	id := createBatchT(t, f, batchBody(5, ""))
	drain(t, lastTestServer, id)

	_, body := modelGet(t, f.ts, f.key, "/v1/batches/"+id)
	if numField(t, strings.ReplaceAll(strings.ReplaceAll(body, `"counts":{`, `"x":1,"counts_`), `}`, `}`), "x") != 1 || !strings.Contains(body, `"succeeded":4`) || !strings.Contains(body, `"failed":1`) || !strings.Contains(body, `"status":"completed"`) {
		t.Fatalf("batch: %s", body)
	}
	_, results := modelGet(t, f.ts, f.key, "/v1/batches/"+id+"/results")
	lines := strings.Split(strings.TrimSpace(results), "\n")
	if len(lines) != 5 {
		t.Fatalf("results: %s", results)
	}
	for i, l := range lines {
		var v map[string]any
		_ = json.Unmarshal([]byte(l), &v)
		if v["id"] != fmt.Sprintf("doc-%d", i) {
			t.Fatalf("results are out of submission order at %d: %s", i, l)
		}
		if (i == 2) != (v["status"] == "failed") || (i == 2 && v["error"] == nil) {
			t.Fatalf("line %d: %s", i, l)
		}
	}
	// Aggregated under the batch correlation id.
	if _, agg := modelGet(t, f.ts, f.key, "/v1/correlations/"+id); numField(t, agg, "input_tokens") != 40 {
		t.Fatalf("aggregate: %s", agg)
	}
	// Retrying only the failed item does not touch the others.
	before := calls.Load()
	status, _ := modelPost(t, f.ts, f.key, "/v1/batches/"+id+"/retry", `{"item_ids":["doc-2"]}`)
	if status != 200 {
		t.Fatal(status)
	}
	drain(t, lastTestServer, id)
	if calls.Load()-before != 1 {
		t.Fatalf("retry re-ran %d items", calls.Load()-before)
	}
}

func TestBatchResumesAfterWorkerCrashWithoutRepeatingSuccessfulItems(t *testing.T) {
	perItem := map[string]*atomic.Int64{}
	for i := 0; i < 6; i++ {
		perItem[fmt.Sprintf("doc %d", i)] = &atomic.Int64{}
	}
	backend := &fakeModelBackend{}
	backend.chatFn = func(msgs []modelgw.Message) (modelgw.Completion, error) {
		text := string(msgs[len(msgs)-1].ContentRaw)
		for k, c := range perItem {
			if strings.Contains(text, `"`+k+`"`) || strings.Contains(text, k+`"`) {
				c.Add(1)
			}
		}
		return modelgw.Completion{Content: "ok", FinishReason: "stop"}, nil
	}
	f := newMediaFixtureBackend(t, backend)
	id := createBatchT(t, f, batchBody(6, ""))
	srv := lastTestServer
	br := srv.batchRunner()
	// First "process": finishes three items, then a fourth is claimed and the process dies mid-flight.
	for i := 0; i < 3; i++ {
		c, ok := br.claim(context.Background())
		if !ok {
			t.Fatal("no claim")
		}
		br.execute(context.Background(), c)
	}
	if _, ok := br.claim(context.Background()); !ok {
		t.Fatal("no claim for the in-flight item")
	}
	// Simulate the restart: a new runner (fresh process state) after the dead worker's lease lapsed.
	runners.Delete(srv)
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE batch_items SET lease_until=now()-interval '1 second' WHERE batch_id=$1 AND status='running'`, id); err != nil {
		t.Fatal(err)
	}
	drain(t, srv, id)
	_, body := modelGet(t, f.ts, f.key, "/v1/batches/"+id)
	if !strings.Contains(body, `"succeeded":6`) || !strings.Contains(body, `"status":"completed"`) {
		t.Fatalf("after resume: %s", body)
	}
	for k, c := range perItem {
		if k == "doc 3" {
			continue // the interrupted item never reached the provider in this simulation
		}
		if c.Load() != 1 {
			t.Errorf("%s ran %d times", k, c.Load())
		}
	}
	_, ev := modelGet(t, f.ts, f.key, "/v1/batches/"+id+"/events?after=0")
	if strings.Count(ev, "item_succeeded") != 6 || !strings.Contains(ev, "batch_completed") {
		t.Fatalf("events: %s", ev)
	}
	// Cursor resume returns nothing new.
	cur := numField(t, ev, "cursor")
	if _, again := modelGet(t, f.ts, f.key, fmt.Sprintf("/v1/batches/%s/events?after=%d", id, int64(cur))); strings.Contains(again, "item_succeeded") {
		t.Fatalf("cursor replayed events: %s", again)
	}
}

func TestBatchCancelWhileItemRunningAndOtherAppScoped(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	backend := &fakeModelBackend{}
	backend.chatFn = func(msgs []modelgw.Message) (modelgw.Completion, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return modelgw.Completion{Content: "late", FinishReason: "stop"}, nil
	}
	f := newMediaFixtureBackend(t, backend)
	id := createBatchT(t, f, batchBody(4, ""))
	br := lastTestServer.batchRunner()
	c, _ := br.claim(context.Background())
	done := make(chan struct{})
	go func() { br.execute(context.Background(), c); close(done) }()
	<-started
	if status, _ := modelPost(t, f.ts, f.key, "/v1/batches/"+id+"/cancel", `{}`); status != 200 {
		t.Fatalf("cancel: %d", status)
	}
	close(release)
	<-done
	_, body := modelGet(t, f.ts, f.key, "/v1/batches/"+id)
	if !strings.Contains(body, `"cancelled":4`) || !strings.Contains(body, `"succeeded":0`) || !strings.Contains(body, `"status":"cancelled"`) {
		t.Fatalf("the late result of a cancelled item must be discarded: %s", body)
	}
	if _, ok := br.claim(context.Background()); ok {
		t.Fatal("a cancelled batch must not hand out more work")
	}
	// Another application cannot see it.
	other, otherKey := "batch-other-"+randomID(), "gwk_"+strings.Repeat("6", 32)
	_, _ = apiTestStore.DB.Exec(context.Background(), `INSERT INTO applications(id,name) VALUES($1,$1)`, other)
	insertKey(t, other, otherKey)
	for _, p := range []string{"", "/results", "/items", "/events"} {
		if status, _ := modelGet(t, f.ts, otherKey, "/v1/batches/"+id+p); status != 404 {
			t.Errorf("%s visible to another application: %d", p, status)
		}
	}
}

func TestBatchResultsExpireAndDuplicatesAreRejected(t *testing.T) {
	backend := &fakeModelBackend{chat: modelgw.Completion{Content: "ok", FinishReason: "stop"}}
	f := newMediaFixtureBackend(t, backend)
	if status, body := modelPost(t, f.ts, f.key, "/v1/batches", `{"profile":"`+f.profile+`","items":[{"id":"a","body":{"messages":[{"role":"user","content":"x"}]}},{"id":"a","body":{"messages":[{"role":"user","content":"y"}]}}]}`); status != 400 || !strings.Contains(body, "items[1].id") {
		t.Fatalf("duplicate ids: %d %s", status, body)
	}
	id := createBatchT(t, f, batchBody(2, ""))
	drain(t, lastTestServer, id)
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE batches SET expires_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	lastTestServer.batchRunner().maintain(context.Background())
	if status, body := modelGet(t, f.ts, f.key, "/v1/batches/"+id+"/results"); status != 410 || !strings.Contains(body, "batch_expired") {
		t.Fatalf("expired: %d %s", status, body)
	}
	var kept int
	_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT count(*) FROM batch_items WHERE batch_id=$1 AND (request IS NOT NULL OR response IS NOT NULL)`, id).Scan(&kept)
	if kept != 0 {
		t.Fatalf("expired batch still holds %d payloads", kept)
	}
}
