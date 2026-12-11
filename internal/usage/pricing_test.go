package usage

import (
	"testing"
	"time"
)

func TestComputeCostSemantics(t *testing.T) {
	now := time.Now().UTC()
	repUSD := 0.0125
	res := ComputeCost(t.Context(), nil, "openai", "gpt-5", now, TokenCounts{InputTokens: 1000, OutputTokens: 500}, &repUSD, "", false)
	if res.CostMicros == nil || *res.CostMicros != 12500 {
		t.Fatalf("expected 12500 micros, got %+v", res.CostMicros)
	}
	if res.CostBasis != CostBasisProviderReported || res.UsageSource != UsageSourceProviderEvent {
		t.Fatalf("unexpected basis/source: %+v", res)
	}

	// Subscription CLI with tokens
	subWithTok := ComputeCost(t.Context(), nil, "codex", "gpt-5.3", now, TokenCounts{InputTokens: 200, OutputTokens: 100}, nil, "subscription", true)
	if subWithTok.CostMicros != nil || subWithTok.CostUSD != nil {
		t.Fatalf("subscription cost must be nil, got %+v", subWithTok)
	}
	if subWithTok.CostBasis != CostBasisSubscription || subWithTok.UsageSource != UsageSourceCLIEvent {
		t.Fatalf("unexpected subscription basis/source: %+v", subWithTok)
	}

	// Subscription CLI without tokens
	subNoTok := ComputeCost(t.Context(), nil, "claude_code", "sonnet", now, TokenCounts{}, nil, "subscription", true)
	if subNoTok.CostMicros != nil || subNoTok.CostBasis != CostBasisSubscription || subNoTok.UsageSource != UsageSourceNone {
		t.Fatalf("unexpected sub without tokens: %+v", subNoTok)
	}

	// Unknown when no reported cost and no price table
	unk := ComputeCost(t.Context(), nil, "custom", "foo", now, TokenCounts{}, nil, "api_key", false)
	if unk.CostMicros != nil || unk.CostBasis != CostBasisUnknown || unk.UsageSource != UsageSourceNone {
		t.Fatalf("unexpected unknown result: %+v", unk)
	}
}
