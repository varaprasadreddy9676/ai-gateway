package admission

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultReserveUSD is held for every paid operation of an application with a budget, because the
// real cost is unknown until the provider answers. GW_BUDGET_RESERVE_USD overrides it. Unpriced
// work therefore consumes budget conservatively instead of being free.
const DefaultReserveUSD = 0.05

// ReserveMicros is the amount held per operation.
func ReserveMicros() int64 {
	usd := DefaultReserveUSD
	if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("GW_BUDGET_RESERVE_USD")), 64); err == nil && v >= 0 {
		usd = v
	}
	return int64(usd * 1_000_000)
}

const openReservations = `COALESCE((SELECT SUM(micros) FROM budget_reservations r
	WHERE r.application_id=$1 AND r.settled_at IS NULL AND r.released_at IS NULL AND r.expires_at > now()
	  AND (r.task_id IS NULL OR EXISTS (SELECT 1 FROM tasks t WHERE t.id=r.task_id AND t.status IN ('queued','running')))),0)`

// Reserve holds micros of the application's remaining monthly budget before work is dispatched. It
// locks the application row, so simultaneous calls at the boundary are serialised and cannot spend
// the same balance twice. Applications without a budget are not tracked. The returned id is 0 when
// nothing was reserved. Call it in the transaction that creates the work (tx) or in its own.
func Reserve(ctx context.Context, tx pgx.Tx, applicationID, taskID string, micros int64, ttl time.Duration) (int64, error) {
	var budgetUSD float64
	var basis string
	if err := tx.QueryRow(ctx, `SELECT budget_usd, COALESCE(NULLIF(budget_basis,''),'reported_only') FROM applications WHERE id=$1 FOR UPDATE`, applicationID).Scan(&budgetUSD, &basis); err != nil {
		return 0, err
	}
	if budgetUSD <= 0 || micros <= 0 {
		return 0, nil
	}
	var spent, reserved int64
	if err := tx.QueryRow(ctx, `SELECT
			COALESCE(SUM(COALESCE(cost_micros, ROUND(COALESCE(cost_usd, 0) * 1000000)::bigint))
				FILTER (WHERE cost_basis = 'provider_reported'
					OR ($2 = 'include_estimated' AND cost_basis = 'computed')
					OR (cost_basis = 'unknown' AND cost_usd IS NOT NULL)), 0)
			FROM requests WHERE application_id=$1 AND started_at >= date_trunc('month', now())`, applicationID, basis).Scan(&spent); err != nil {
		return 0, err
	}
	if err := tx.QueryRow(ctx, `SELECT `+openReservations, applicationID).Scan(&reserved); err != nil {
		return 0, err
	}
	budgetMicros := int64(budgetUSD * 1_000_000)
	if spent+reserved+micros > budgetMicros {
		return 0, &BudgetError{BudgetUSD: budgetUSD, SpentUSD: float64(spent+reserved) / 1_000_000.0, SpentMicros: spent + reserved,
			Basis: basis, Period: time.Now().UTC().Format("2006-01")}
	}
	var id int64
	var task any
	if taskID != "" {
		task = taskID
	}
	err := tx.QueryRow(ctx, `INSERT INTO budget_reservations(application_id,task_id,micros,expires_at) VALUES($1,$2,$3,now()+make_interval(secs => $4)) RETURNING id`,
		applicationID, task, micros, ttl.Seconds()).Scan(&id)
	return id, err
}

// ReserveDirect reserves in its own short transaction, for requests that create no task row.
func ReserveDirect(ctx context.Context, db *pgxpool.Pool, applicationID string, micros int64, ttl time.Duration) (int64, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	id, err := Reserve(ctx, tx, applicationID, "", micros, ttl)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// Settle marks a reservation spent: the real cost is now in the request records.
func Settle(ctx context.Context, db *pgxpool.Pool, id int64) {
	if id != 0 {
		_, _ = db.Exec(ctx, `UPDATE budget_reservations SET settled_at=now() WHERE id=$1 AND settled_at IS NULL AND released_at IS NULL`, id)
	}
}

// Release returns a reservation unspent, for cancellation or a request that never reached a provider.
func Release(ctx context.Context, db *pgxpool.Pool, id int64) {
	if id != 0 {
		_, _ = db.Exec(ctx, `UPDATE budget_reservations SET released_at=now() WHERE id=$1 AND settled_at IS NULL AND released_at IS NULL`, id)
	}
}
