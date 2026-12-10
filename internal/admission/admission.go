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
	BudgetUSD float64
	SpentUSD  float64
	Period    string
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
	if err := tx.QueryRow(ctx, `SELECT max_inflight, priority, budget_usd FROM applications WHERE id=$1`, applicationID).
		Scan(&maxInflight, &priority, &budgetUSD); err != nil {
		return 0, err
	}
	if budgetUSD > 0 {
		var spent float64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(cost_usd),0) FROM requests
			WHERE application_id=$1 AND started_at >= date_trunc('month', now())`, applicationID).Scan(&spent); err != nil {
			return 0, err
		}
		if spent >= budgetUSD {
			return priority, &BudgetError{BudgetUSD: budgetUSD, SpentUSD: spent, Period: time.Now().UTC().Format("2006-01")}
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
