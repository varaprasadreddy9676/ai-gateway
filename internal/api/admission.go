package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/varaprasadreddy9676/ai-gateway/internal/admission"
)

// admissionFailure writes the 429 for a rejected submission and reports whether it handled the
// error. The Retry-After header matches the admission package's advice.
func admissionFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	var limited *admission.LimitError
	if !errors.As(err, &limited) {
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(limited.RetryAfter.Seconds())))
	fail(w, r, http.StatusTooManyRequests, "rate_limited", "too many tasks in flight for this application", map[string]any{
		"inflight": limited.Inflight,
		"limit":    limited.Limit,
	})
	return true
}

// budgetFailure writes the 429 for an exhausted application budget and reports whether it
// handled the error.
func budgetFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	var budget *admission.BudgetError
	if !errors.As(err, &budget) {
		return false
	}
	fail(w, r, http.StatusTooManyRequests, "budget_exceeded", "the application's monthly budget is exhausted", map[string]any{
		"budget_usd": budget.BudgetUSD,
		"spent_usd":  budget.SpentUSD,
		"period":     budget.Period,
	})
	return true
}
