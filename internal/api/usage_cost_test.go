package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/varaprasadreddy9676/ai-gateway/internal/usage"
)

func TestModelPricesVersioningBudgetBasisAndGroupedUsage(t *testing.T) {
	ts, admin := testServer(t)
	ctx := t.Context()

	// Create two price versions: old price $1/1M input ($2/1M output), new price $10/1M input ($20/1M output)
	tOld := time.Now().UTC().Add(-2 * time.Hour)
	tNew := time.Now().UTC().Add(-30 * time.Minute)
	st, p1 := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/usage/prices", admin, map[string]any{
		"engine":               "openai",
		"model":                "gpt-test",
		"input_micros_per_1m":  1_000_000,
		"output_micros_per_1m": 2_000_000,
		"effective_from":       tOld.Format(time.RFC3339),
	})
	if st != http.StatusCreated || p1["model"] != "gpt-test" {
		t.Fatalf("create p1 status=%d body=%v", st, p1)
	}
	st, _ = requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/usage/prices", admin, map[string]any{
		"engine":               "openai",
		"model":                "gpt-test",
		"input_micros_per_1m":  10_000_000,
		"output_micros_per_1m": 20_000_000,
		"effective_from":       tNew.Format(time.RFC3339),
	})
	if st != http.StatusCreated {
		t.Fatalf("create p2 status=%d", st)
	}

	// Verify effective price at old timestamp vs current timestamp
	oldCost := usage.ComputeCost(ctx, apiTestStore.DB, "openai", "gpt-test", tOld.Add(5*time.Minute), usage.TokenCounts{
		InputTokens: 1_000_000, OutputTokens: 1_000_000,
	}, nil, "api_key", false)
	if oldCost.CostMicros == nil || *oldCost.CostMicros != 3_000_000 || oldCost.CostBasis != usage.CostBasisComputed {
		t.Fatalf("expected old computed cost 3_000_000 micros, got %+v", oldCost)
	}
	newCost := usage.ComputeCost(ctx, apiTestStore.DB, "openai", "gpt-test", time.Now().UTC(), usage.TokenCounts{
		InputTokens: 1_000_000, OutputTokens: 1_000_000,
	}, nil, "api_key", false)
	if newCost.CostMicros == nil || *newCost.CostMicros != 30_000_000 {
		t.Fatalf("expected new computed cost 30_000_000 micros, got %+v", newCost)
	}

	// Create application with $1 budget and reported_only basis
	st, app := requestJSON(t, http.MethodPost, ts.URL+"/admin/v1/applications", admin, map[string]any{
		"name":         "budget-basis-app",
		"budget_usd":   1.0,
		"budget_basis": "reported_only",
	})
	if st != http.StatusCreated {
		t.Fatalf("create app status=%d body=%v", st, app)
	}
	appID := app["id"].(string)

	// Insert a computed $2 request (exceeds $1 budget ONLY if include_estimated is enabled)
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO requests(application_id,profile,kind,engine,model,started_at,duration_ms,status,input_tokens,output_tokens,cost_micros,cost_usd,cost_basis,usage_source)
		VALUES($1,'chat-p','chat','openai','gpt-test',now(),10,'succeeded',1000,500,2000000,2.0,'computed','provider_event')`, appID); err != nil {
		t.Fatal(err)
	}

	// reported_only spend must stay 0
	st, details := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/applications/"+appID+"/details", admin, nil)
	if st != http.StatusOK || details["budget_basis"] != "reported_only" || details["budget_spend_micros"] != float64(0) {
		t.Fatalf("expected 0 spend on reported_only, got %d %v", st, details)
	}

	// Switch to include_estimated
	st, _ = requestJSON(t, http.MethodPut, ts.URL+"/admin/v1/applications/"+appID, admin, map[string]any{
		"name":         "budget-basis-app",
		"budget_basis": "include_estimated",
	})
	if st != http.StatusOK {
		t.Fatalf("update budget_basis status=%d", st)
	}
	st, details2 := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/applications/"+appID+"/details", admin, nil)
	if st != http.StatusOK || details2["budget_basis"] != "include_estimated" || details2["budget_spend_micros"] != float64(2_000_000) || details2["budget_included_estimated"] != true {
		t.Fatalf("expected 2000000 spend with include_estimated, got %d %v", st, details2)
	}

	// Test grouped usage query
	st, grouped := requestJSON(t, http.MethodGet, ts.URL+"/admin/v1/usage?group_by=app&window=24h&cost_basis=computed", admin, nil)
	if st != http.StatusOK || grouped["group_by"] != "app" {
		t.Fatalf("grouped usage status=%d body=%v", st, grouped)
	}
	groups, _ := grouped["groups"].([]any)
	if len(groups) != 1 {
		t.Fatalf("expected 1 grouped row, got %v", grouped)
	}
}
