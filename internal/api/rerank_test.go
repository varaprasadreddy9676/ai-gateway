package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func declareRerank(t *testing.T, f *mediaFixture) {
	t.Helper()
	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE accounts SET config = config || '{"supports_rerank":true}'::jsonb WHERE id IN (SELECT account_id FROM application_accounts WHERE application_id=(SELECT application_id FROM app_keys WHERE prefix=$1))`, f.key[:12]); err != nil {
		t.Fatal(err)
	}
}

// providerScores makes the mock reranker answer with the given relevance per index, in provider order.
func providerScores(f *mediaFixture, scores []float64, captured *string) {
	f.respond = nil
	f.onBody = func(raw []byte) {
		if captured != nil {
			*captured = string(raw)
		}
	}
	results := make([]map[string]any, len(scores))
	for i, s := range scores {
		results[i] = map[string]any{"index": i, "relevance_score": s}
	}
	body, _ := json.Marshal(map[string]any{"results": results})
	f.respond = func(w http.ResponseWriter) { _, _ = w.Write(body) }
}

func TestRerankOrdersTiesDuplicatesAndMultilingual(t *testing.T) {
	f := newMediaFixtureBackend(t, &fakeModelBackend{})
	declareRerank(t, f)
	docs := []string{"café açaí", "重置密码", "same", "same", "वापसी नीति"}
	scores := []float64{0.2, 0.9, 0.5, 0.5, 0.9}
	var sent string
	providerScores(f, scores, &sent)
	req, _ := json.Marshal(map[string]any{"model": f.profile, "query": "mot de passe", "documents": docs, "top_k": 4})
	status, body := modelPost(t, f.ts, f.key, "/v1/rerank", string(req))
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	var out struct {
		Results []struct {
			Index int     `json:"index"`
			Score float64 `json:"score"`
		} `json:"results"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	got := make([]int, len(out.Results))
	for i, r := range out.Results {
		got[i] = r.Index
	}
	// 0.9 ties (indices 1 and 4) then 0.5 ties (2 and 3, duplicates kept distinct), original order on ties.
	if fmt.Sprint(got) != "[1 4 2 3]" {
		t.Fatalf("order %v", got)
	}
	for _, r := range out.Results {
		if r.Index < 0 || r.Index >= len(docs) {
			t.Fatalf("index %d is not in the original input", r.Index)
		}
	}
	if strings.Contains(body, "same") || strings.Contains(body, "重置密码") {
		t.Fatalf("results must not echo document text: %s", body)
	}
	if !strings.Contains(sent, "重置密码") || !strings.Contains(sent, `"top_n":4`) {
		t.Fatalf("provider request: %s", sent)
	}
	var units int64
	_ = apiTestStore.DB.QueryRow(context.Background(), `SELECT units FROM requests WHERE kind='rerank' ORDER BY id DESC LIMIT 1`).Scan(&units)
	if units != 5 {
		t.Fatalf("metered %d documents", units)
	}
}

func TestRerankValidationAndUnsupportedTargetsNeverReachProvider(t *testing.T) {
	f := newMediaFixtureBackend(t, &fakeModelBackend{})
	long := strings.Repeat("x", 33<<10)
	cases := map[string]string{
		"top_k zero":       `{"model":"%s","query":"q","documents":["a"],"top_k":0}`,
		"top_k too big":    `{"model":"%s","query":"q","documents":["a","b"],"top_k":3}`,
		"no documents":     `{"model":"%s","query":"q","documents":[]}`,
		"empty document":   `{"model":"%s","query":"q","documents":["a"," "]}`,
		"empty query":      `{"model":"%s","query":"","documents":["a"]}`,
		"document too big": `{"model":"%s","query":"q","documents":["` + long + `"]}`,
	}
	for name, tpl := range cases {
		if status, _ := modelPost(t, f.ts, f.key, "/v1/rerank", fmt.Sprintf(tpl, f.profile)); status != 400 {
			t.Errorf("%s: %d", name, status)
		}
	}
	// A valid request to a target that has not declared rerank support is refused before dispatch.
	before := f.calls.Load()
	status, body := modelPost(t, f.ts, f.key, "/v1/rerank", fmt.Sprintf(`{"model":"%s","query":"q","documents":["a","b"]}`, f.profile))
	if status != 400 || !strings.Contains(body, "unsupported_capability") || f.calls.Load() != before {
		t.Fatalf("%d %s calls=%d", status, body, f.calls.Load()-before)
	}
	// Invalid provider output (index outside the request) is rejected, not passed on.
	declareRerank(t, f)
	f.respond = func(w http.ResponseWriter) {
		_, _ = w.Write([]byte(`{"results":[{"index":7,"relevance_score":1}]}`))
	}
	if status, _ := modelPost(t, f.ts, f.key, "/v1/rerank", fmt.Sprintf(`{"model":"%s","query":"q","documents":["a","b"]}`, f.profile)); status != 502 {
		t.Fatalf("out-of-range provider index: %d", status)
	}
	_ = io.Discard
}
