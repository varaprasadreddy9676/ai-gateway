package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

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
		"budget_usd":                budget.BudgetUSD,
		"spent_usd":                 budget.SpentUSD,
		"budget_spend_micros":       budget.SpentMicros,
		"budget_basis":              budget.Basis,
		"budget_included_estimated": budget.IncludedEstimated,
		"period":                    budget.Period,
	})
	return true
}

// admitKey enforces the calling application key's per-minute request limit. Keys created by the
// admin API carry their limit in the request context; requests without an app key (internal or
// tests) are unlimited.
func (s *Server) admitKey(ctx context.Context, r *http.Request) error {
	key := appKey(r)
	if key.ID == "" || key.RateLimit <= 0 {
		return nil
	}
	return admission.AdmitKey(ctx, s.Store.DB, key.ID, key.RateLimit)
}

// keyRateFailure writes the 429 for an exhausted key limit and reports whether it handled it.
func keyRateFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	var limited *admission.KeyRateLimitError
	if !errors.As(err, &limited) {
		return false
	}
	seconds := int(math.Ceil(limited.RetryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	fail(w, r, http.StatusTooManyRequests, "rate_limited", "application key rate limit exceeded", map[string]any{
		"limit":               limited.Limit,
		"window":              "minute",
		"retry_after_seconds": seconds,
	})
	return true
}

// reserveSpend holds budget for one direct (task-less) paid operation. It answers 429
// budget_exceeded and returns ok=false when the remaining balance cannot cover it. The returned
// function drops the hold; call it when the operation ends, whatever the outcome.
func (s *Server) reserveSpend(w http.ResponseWriter, r *http.Request) (func(), bool) {
	id, err := admission.ReserveDirect(r.Context(), s.Store.DB, appID(r), admission.ReserveMicros(), 15*time.Minute)
	if err != nil {
		if budgetFailure(w, r, err) {
			s.maybeBudgetAlert(r.Context(), appID(r))
			return nil, false
		}
		internalError(w, r)
		return nil, false
	}
	return func() { admission.Settle(context.WithoutCancel(r.Context()), s.Store.DB, id) }, true
}
