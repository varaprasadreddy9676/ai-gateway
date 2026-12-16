package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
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
	if idx, why := loadEmbeddingLimits().validate(input); why != "" {
		details := map[string]any{"reason": why}
		if idx >= 0 {
			details["index"] = idx
		}
		fail(w, r, 400, "invalid_embedding_input", why, details)
		return
	}
	if err := s.admitKey(r.Context(), r); err != nil {
		if keyRateFailure(w, r, err) {
			return
		}
		internalError(w, r)
		return
	}
	pin, pinErr := s.embeddingPin(r.Context(), appID(r), in.Model)
	if pinErr != nil {
		s.taskFailure(w, r, pinErr)
		return
	}
	tried := map[string]bool{}
	candidate, err := s.selectEmbeddingTarget(r, in.Model, pin, tried)
	if err != nil {
		s.embeddingSelectFailure(w, r, err, pin)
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
			if bad := checkEmbeddingResult(out, len(input), pin); bad != "" {
				s.recordUsage(r, "embedding", in.Model, candidate, attemptStarted, "failed", errors.New(bad), modelgw.Usage{}, nil, "")
				fail(w, r, 502, "invalid_provider_response", bad, nil)
				return
			}
			inputTokens := out.Usage.PromptTokens
			u := modelgw.Usage{InputTokens: &inputTokens, CostUSD: out.Usage.Cost}
			s.recordUsage(r, "embedding", in.Model, candidate, attemptStarted, "succeeded", nil, u, nil, "")
			sort.SliceStable(out.Data, func(i, j int) bool { return out.Data[i].Index < out.Data[j].Index })
			space := pin.Space
			if space == "" {
				space = s.targetSpace(r.Context(), in.Model, candidate.Engine, candidate.Model)
			}
			if space != "" {
				w.Header().Set("X-Embedding-Space", space)
			}
			writeJSON(w, 200, map[string]any{"object": out.Object, "data": out.Data, "model": out.Model, "usage": out.Usage, "embedding_space": nilIfEmpty(space), "dimensions": firstDim(out)})
			return
		}
		if !retryableModelError(callErr) {
			s.recordUsage(r, "embedding", in.Model, candidate, attemptStarted, "failed", callErr, modelgw.Usage{}, nil, "")
			modelFailure(w, r, callErr)
			return
		}
		_ = router.RecordFailure(r.Context(), s.Store.DB, candidate.AccountID, retryAfter(callErr))
		failedCandidate := candidate
		next, err := s.selectEmbeddingTarget(r, in.Model, pin, tried)
		if err != nil {
			s.recordUsage(r, "embedding", in.Model, failedCandidate, attemptStarted, "failed", callErr, modelgw.Usage{}, nil, "")
			if errors.Is(err, errEmbeddingSpaceMismatch) {
				s.embeddingSelectFailure(w, r, err, pin)
				return
			}
			modelFailure(w, r, callErr)
			return
		}
		candidate = next
	}
}
