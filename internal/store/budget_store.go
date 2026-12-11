package store

import (
	"context"
	"time"
)

// MonthSpend breaks down an application's monthly budget usage and policy.
type MonthSpend struct {
	SpentUSD          float64
	SpentMicros       int64
	Basis             string
	IncludedEstimated bool
}

// ApplicationMonthSpend is the recorded cost of this application's requests since the start of
// the current UTC month honoring the application's budget_basis policy.
func (s *Store) ApplicationMonthSpend(ctx context.Context, appID string) (float64, error) {
	m, err := s.ApplicationMonthSpendDetailed(ctx, appID)
	return m.SpentUSD, err
}

// ApplicationMonthSpendDetailed returns both micros/USD spend and whether estimated costs were included.
func (s *Store) ApplicationMonthSpendDetailed(ctx context.Context, appID string) (MonthSpend, error) {
	var basis string
	if err := s.DB.QueryRow(ctx, `SELECT COALESCE(NULLIF(budget_basis,''), 'reported_only') FROM applications WHERE id=$1`, appID).Scan(&basis); err != nil {
		basis = "reported_only"
	}
	var micros int64
	var estimatedCount int64
	err := s.DB.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(COALESCE(cost_micros, ROUND(COALESCE(cost_usd, 0) * 1000000)::bigint))
				FILTER (WHERE cost_basis = 'provider_reported'
					OR ($2 = 'include_estimated' AND cost_basis = 'computed')
					OR (cost_basis = 'unknown' AND cost_usd IS NOT NULL)), 0),
			COUNT(*) FILTER (WHERE $2 = 'include_estimated' AND cost_basis = 'computed')
		FROM requests
		WHERE application_id = $1 AND started_at >= date_trunc('month', now())`, appID, basis).
		Scan(&micros, &estimatedCount)
	return MonthSpend{
		SpentUSD:          float64(micros) / 1_000_000.0,
		SpentMicros:       micros,
		Basis:             basis,
		IncludedEstimated: basis == "include_estimated" && estimatedCount > 0,
	}, err
}

// ClaimBudgetAlert marks the current month as alerted for the application. It reports false when
// an alert was already sent this month, so concurrent submissions notify only once.
func (s *Store) ClaimBudgetAlert(ctx context.Context, appID string, month time.Time) (bool, error) {
	tag, err := s.DB.Exec(ctx, `UPDATE applications SET budget_alert_period=$2
		WHERE id=$1 AND (budget_alert_period IS NULL OR budget_alert_period < $2)`, appID, month)
	return tag.RowsAffected() > 0, err
}
