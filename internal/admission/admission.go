// Package admission enforces per-application limits before a task enters the queue.
package admission

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// DefaultRetryAfter is how long a rejected client is told to wait before retrying.
const DefaultRetryAfter = 5 * time.Second

// LimitError means the application already has its maximum number of queued or running tasks.
type LimitError struct {
	Inflight   int
	Limit      int
	RetryAfter time.Duration
}

func (e *LimitError) Error() string {
	return "too many tasks in flight for this application"
}

// BudgetError means the application has spent its monthly budget.
type BudgetError struct {
	BudgetUSD         float64
	SpentUSD          float64
	SpentMicros       int64
	Basis             string
	IncludedEstimated bool
	Period            string
}

func (e *BudgetError) Error() string {
	return "application budget exhausted"
}

// Admit rejects a submission when the application already has its limit of queued or running
// tasks, and returns the application's queue priority when it is admitted. Call it inside the
// transaction that inserts the task. The application row is locked while the tasks are counted,
// so concurrent submissions for one application serialise.
func Admit(ctx context.Context, tx pgx.Tx, applicationID string) (int, error) {
	var maxInflight, priority int
	var budgetUSD float64
	var basis string
	if err := tx.QueryRow(ctx, `SELECT max_inflight, priority, budget_usd, COALESCE(NULLIF(budget_basis,''),'reported_only') FROM applications WHERE id=$1`, applicationID).
		Scan(&maxInflight, &priority, &budgetUSD, &basis); err != nil {
		return 0, err
	}
	if budgetUSD > 0 {
		var spentMicros, estimatedCount int64
		if err := tx.QueryRow(ctx, `SELECT
			COALESCE(SUM(COALESCE(cost_micros, ROUND(COALESCE(cost_usd, 0) * 1000000)::bigint))
				FILTER (WHERE cost_basis = 'provider_reported'
					OR ($2 = 'include_estimated' AND cost_basis = 'computed')
					OR (cost_basis = 'unknown' AND cost_usd IS NOT NULL)), 0),
			COUNT(*) FILTER (WHERE $2 = 'include_estimated' AND cost_basis = 'computed')
			FROM requests
			WHERE application_id=$1 AND started_at >= date_trunc('month', now())`, applicationID, basis).
			Scan(&spentMicros, &estimatedCount); err != nil {
			return 0, err
		}
		spent := float64(spentMicros) / 1_000_000.0
		if spent >= budgetUSD {
			return priority, &BudgetError{
				BudgetUSD:         budgetUSD,
				SpentUSD:          spent,
				SpentMicros:       spentMicros,
				Basis:             basis,
				IncludedEstimated: basis == "include_estimated" && estimatedCount > 0,
				Period:            time.Now().UTC().Format("2006-01"),
			}
		}
	}
	if effectiveLimit(maxInflight) <= 0 {
		return priority, nil
	}
	if err := tx.QueryRow(ctx, `SELECT max_inflight, priority FROM applications WHERE id=$1 FOR UPDATE`, applicationID).Scan(&maxInflight, &priority); err != nil {
		return 0, err
	}
	limit := effectiveLimit(maxInflight)
	if limit <= 0 {
		return priority, nil
	}
	var inflight int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE application_id=$1 AND status IN ('queued','running')`, applicationID).Scan(&inflight); err != nil {
		return 0, err
	}
	if inflight >= limit {
		return priority, &LimitError{Inflight: inflight, Limit: limit, RetryAfter: DefaultRetryAfter}
	}
	return priority, nil
}

// effectiveLimit is the application's own value when set, else GW_APP_MAX_INFLIGHT. Zero means
// unlimited, so an install with no limits configured behaves exactly as before.
func effectiveLimit(perApp int) int {
	if perApp > 0 {
		return perApp
	}
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("GW_APP_MAX_INFLIGHT")))
	if err != nil || n < 0 {
		return 0
	}
	return n
}
