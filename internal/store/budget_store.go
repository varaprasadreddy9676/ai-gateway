package store

import (
	"context"
	"time"
)

// ApplicationMonthSpend is the recorded cost of this application's requests since the start of
// the current UTC month.
func (s *Store) ApplicationMonthSpend(ctx context.Context, appID string) (float64, error) {
	var spent float64
	err := s.DB.QueryRow(ctx, `SELECT COALESCE(SUM(cost_usd),0) FROM requests
		WHERE application_id=$1 AND started_at >= date_trunc('month', now())`, appID).Scan(&spent)
	return spent, err
}

// ClaimBudgetAlert marks the current month as alerted for the application. It reports false when
// an alert was already sent this month, so concurrent submissions notify only once.
func (s *Store) ClaimBudgetAlert(ctx context.Context, appID string, month time.Time) (bool, error) {
	tag, err := s.DB.Exec(ctx, `UPDATE applications SET budget_alert_period=$2
		WHERE id=$1 AND (budget_alert_period IS NULL OR budget_alert_period < $2)`, appID, month)
	return tag.RowsAffected() > 0, err
}
