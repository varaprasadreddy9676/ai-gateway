package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

type rerankRequest struct {
	Model     string   `json:"model"`
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
	TopK      *int     `json:"top_k"`
}

func rerankMaxDocs() int       { return int(envInt64Value("GW_RERANK_MAX_DOCS", 100)) }
func rerankMaxDocBytes() int   { return int(envInt64Value("GW_RERANK_MAX_DOC_BYTES", 32<<10)) }
func rerankMaxTotalBytes() int { return int(envInt64Value("GW_RERANK_MAX_TOTAL_BYTES", 1<<20)) }

// rerank reorders caller-supplied documents for a query. The gateway keeps no corpus: documents
// are forwarded for this call only and are never stored, logged or indexed; results contain
// original indices and scores, not text. The application owns retrieval, permissions and citations.
func (s *Server) rerank(w http.ResponseWriter, r *http.Request) {
	var in rerankRequest
	if !decode(w, r, &in) {
		return
	}
	bad := func(field, msg string) { fail(w, r, 400, "invalid_request", msg, map[string]string{"field": field}) }
	switch {
	case strings.TrimSpace(in.Model) == "":
		bad("model", "model (a profile name) is required")
		return
	case strings.TrimSpace(in.Query) == "" || len(in.Query) > 8<<10:
		bad("query", "query is required and at most 8 KiB")
		return
	case len(in.Documents) == 0 || len(in.Documents) > rerankMaxDocs():
		bad("documents", fmt.Sprintf("send 1 to %d documents", rerankMaxDocs()))
		return
	}
	total := 0
	for i, d := range in.Documents {
		if strings.TrimSpace(d) == "" {
			bad(fmt.Sprintf("documents[%d]", i), "documents must not be empty")
			return
		}
		if len(d) > rerankMaxDocBytes() {
			bad(fmt.Sprintf("documents[%d]", i), fmt.Sprintf("a document is at most %d bytes", rerankMaxDocBytes()))
			return
		}
		total += len(d)
	}
	if total > rerankMaxTotalBytes() {
		bad("documents", fmt.Sprintf("documents total at most %d bytes", rerankMaxTotalBytes()))
		return
	}
	topK := len(in.Documents)
	if in.TopK != nil {
		if *in.TopK < 1 || *in.TopK > len(in.Documents) {
			bad("top_k", fmt.Sprintf("top_k must be between 1 and the number of documents (%d)", len(in.Documents)))
			return
		}
		topK = *in.TopK
	}
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	provider, status, typ, message := s.resolveMediaProvider(r, in.Model)
	if provider == nil {
		fail(w, r, status, typ, message, nil)
		return
	}
	// Unsupported targets are rejected before any document leaves the gateway.
	if !provider.rerank {
		fail(w, r, 400, "unsupported_capability", "the selected target does not support reranking; its account must declare config.supports_rerank", nil)
		return
	}
	done, ok := s.reserveSpend(w, r)
	if !ok {
		return
	}
	defer done()
	body, _ := json.Marshal(map[string]any{"model": provider.model, "query": in.Query, "documents": in.Documents, "top_n": topK})
	started := time.Now()
	rec := newBufferedResponse()
	code := s.mediaForward(rec, r, provider, "/rerank", body, "application/json")
	s.recordMedia(r, in.Model, "rerank", provider.engine, provider.account, provider.model, started, code, int64(len(in.Documents)), "documents")
	if code != http.StatusOK {
		rec.forward(w)
		return
	}
	var out struct {
		Results []struct {
			Index int     `json:"index"`
			Score float64 `json:"relevance_score"`
		} `json:"results"`
	}
	if json.Unmarshal(rec.body.Bytes(), &out) != nil || len(out.Results) == 0 {
		fail(w, r, 502, "invalid_provider_response", "the reranker returned an unreadable result", nil)
		return
	}
	seen := map[int]bool{}
	for _, res := range out.Results {
		if res.Index < 0 || res.Index >= len(in.Documents) || seen[res.Index] {
			fail(w, r, 502, "invalid_provider_response", "the reranker returned an index outside the request or a repeated one", nil)
			return
		}
		seen[res.Index] = true
	}
	// Highest score first; ties keep the caller's original order so results are deterministic.
	sort.SliceStable(out.Results, func(i, j int) bool {
		if out.Results[i].Score != out.Results[j].Score {
			return out.Results[i].Score > out.Results[j].Score
		}
		return out.Results[i].Index < out.Results[j].Index
	})
	if len(out.Results) > topK {
		out.Results = out.Results[:topK]
	}
	results := make([]map[string]any, len(out.Results))
	for i, res := range out.Results {
		results[i] = map[string]any{"index": res.Index, "score": res.Score}
	}
	writeJSON(w, 200, map[string]any{
		"object": "list", "model": in.Model, "results": results,
		"score_note": "scores are provider-specific and not comparable across models or profiles",
		"usage":      map[string]any{"documents": len(in.Documents)},
	})
}
