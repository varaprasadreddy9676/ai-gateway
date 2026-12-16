package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
	"github.com/varaprasadreddy9676/ai-gateway/internal/router"
)

type embeddingsRequest struct {
	Model string          `json:"model"`
	Input json.RawMessage `json:"input"`
}

func (s *Server) embeddings(w http.ResponseWriter, r *http.Request) {
	var in embeddingsRequest
	if !decode(w, r, &in) {
		return
	}
	var input []string
	if len(in.Input) == 0 {
		fail(w, r, 400, "invalid_request", "input is required", nil)
		return
	}
	if json.Unmarshal(in.Input, &input) != nil {
		var single string
		if json.Unmarshal(in.Input, &single) != nil {
			fail(w, r, 400, "invalid_request", "input must be a string or array of strings", nil)
			return
		}
		input = []string{single}
	}
	if in.Model == "" || len(input) == 0 {
		fail(w, r, 400, "invalid_request", "model and input are required", nil)
		return
	}
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	candidate, _, err := router.Select(r.Context(), s.Store.DB, appID(r), in.Model, nil)
	if err != nil {
		s.taskFailure(w, r, err)
		return
	}
	if !isModelEngine(candidate.Engine) {
		fail(w, r, 400, "unsupported_capability", "the selected target does not support embeddings", nil)
		return
	}
	if s.ModelGW == nil {
		fail(w, r, 503, "model_unavailable", "model engines are unavailable because Bifrost is not configured", nil)
		return
	}
	done, ok := s.reserveSpend(w, r)
	if !ok {
		return
	}
	defer done()
	tried := map[string]bool{}
	for {
		if r.Context().Err() != nil {
			modelFailure(w, r, r.Context().Err())
			return
		}
		if !isModelEngine(candidate.Engine) {
			fail(w, r, 400, "unsupported_capability", "the selected target does not support embeddings", nil)
			return
		}
		tried[candidate.AccountID] = true
		attemptStarted := time.Now()
		out, callErr := s.ModelGW.Embed(r.Context(), candidate.AccountID, candidate.Model, input)
		if callErr == nil {
			inputTokens := out.Usage.PromptTokens
			u := modelgw.Usage{InputTokens: &inputTokens, CostUSD: out.Usage.Cost}
			s.recordUsage(r, "embedding", in.Model, candidate, attemptStarted, "succeeded", nil, u, nil, "")
			writeJSON(w, 200, out)
			return
		}
		if !retryableModelError(callErr) {
			s.recordUsage(r, "embedding", in.Model, candidate, attemptStarted, "failed", callErr, modelgw.Usage{}, nil, "")
			modelFailure(w, r, callErr)
			return
		}
		_ = router.RecordFailure(r.Context(), s.Store.DB, candidate.AccountID, retryAfter(callErr))
		failedCandidate := candidate
		next, _, err := router.Select(r.Context(), s.Store.DB, appID(r), in.Model, tried)
		if err != nil {
			s.recordUsage(r, "embedding", in.Model, failedCandidate, attemptStarted, "failed", callErr, modelgw.Usage{}, nil, "")
			modelFailure(w, r, callErr)
			return
		}
		candidate = next
	}
}
