package apps

import (
	"errors"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

func TestNormalizeApplication(t *testing.T) {
	cases := []struct {
		name        string
		application store.Application
		want        store.Application
		wantErr     error
	}{
		{"trims the name and defaults priority", store.Application{Name: "  my app  "}, store.Application{Name: "my app", WorkspaceAccessMode: "none", Priority: 2, BudgetAlertPct: 80, BudgetBasis: "reported_only"}, nil},
		{"keeps an explicit priority", store.Application{Name: "app", Priority: 1, MaxInflight: 5, BudgetUSD: 12.5, BudgetAlertPct: 60}, store.Application{Name: "app", WorkspaceAccessMode: "none", Priority: 1, MaxInflight: 5, BudgetUSD: 12.5, BudgetAlertPct: 60, BudgetBasis: "reported_only"}, nil},
		{"rejects a missing name", store.Application{Name: "   "}, store.Application{}, ErrName},
		{"rejects priority zero after defaulting", store.Application{Name: "app", Priority: 0}, store.Application{Name: "app", WorkspaceAccessMode: "none", Priority: 2, BudgetAlertPct: 80, BudgetBasis: "reported_only"}, nil},
		{"rejects priority five", store.Application{Name: "app", Priority: 5}, store.Application{}, ErrPriority},
		{"rejects negative max_inflight", store.Application{Name: "app", MaxInflight: -1}, store.Application{}, ErrMaxInflight},
		{"rejects a negative budget", store.Application{Name: "app", BudgetUSD: -1}, store.Application{}, ErrBudget},
		{"rejects an out-of-range alert threshold", store.Application{Name: "app", BudgetAlertPct: 101}, store.Application{}, ErrBudgetAlert},
		{"writes require read access", store.Application{Name: "app", AllowWorkspaceWrites: true}, store.Application{}, ErrWorkspaceWrites},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.application
			err := normalize(&got)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("normalize error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && got != tc.want {
				t.Fatalf("normalize = %+v, want %+v", got, tc.want)
			}
		})
	}
}
