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

func TestIncludedBreakdownIsBilledOnce(t *testing.T) {
	// 1,000 input (400 cached) and 200 output (50 reasoning): 1,200 total tokens.
	tokens := TokenCounts{InputTokens: 1000, OutputTokens: 200, CachedInputTokens: 400, ReasoningTokens: 50, BreakdownIncluded: true}
	price := ModelPrice{InputMicrosPer1M: 1_000_000, OutputMicrosPer1M: 4_000_000, CachedInputMicrosPer1M: 100_000}
	// 600 uncached*1 + 200 output*4 + 400 cached*0.1 = 600 + 800 + 40 (micro-USD per token)
	if got := priceTokens(tokens, price); got != 600*1_000_000+200*4_000_000+400*100_000 {
		t.Fatalf("reasoning billed at the output rate, got %d", got)
	}
	// A separate reasoning rate replaces the output rate for those 50 tokens only.
	price.ReasoningMicrosPer1M = 8_000_000
	if got := priceTokens(tokens, price); got != 600*1_000_000+150*4_000_000+400*100_000+50*8_000_000 {
		t.Fatalf("separate reasoning rate, got %d", got)
	}
	// Without the flag the legacy additive behaviour (CLI usage reporting) is unchanged.
	tokens.BreakdownIncluded = false
	price.ReasoningMicrosPer1M = 0
	if got := priceTokens(tokens, price); got != 1000*1_000_000+200*4_000_000+400*100_000 {
		t.Fatalf("legacy behaviour changed, got %d", got)
	}
}
