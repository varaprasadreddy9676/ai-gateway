package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errSessionUnavailable = errors.New("session_account_unavailable")

func validateSession(ctx context.Context, db *pgxpool.Pool, app, profile, id string) error {
	if id == "" {
		return nil
	}
	var account *string
	err := db.QueryRow(ctx, `SELECT account_id FROM sessions WHERE id=$1 AND application_id=$2 AND profile=$3 AND NOT delete_requested`, id, app, profile).Scan(&account)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgx.ErrNoRows
	}
	if err != nil {
		return err
	}
	if account == nil {
		return nil
	}
	var available bool
	err = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM application_accounts aa JOIN accounts a ON a.id=aa.account_id JOIN profile_targets t ON t.engine=a.engine JOIN profiles p ON p.id=t.profile_id WHERE aa.application_id=$1 AND a.id=$2 AND p.name=$3 AND (t.account_id IS NULL OR t.account_id=a.id) AND a.enabled AND a.health<>'down' AND (a.cooldown_until IS NULL OR a.cooldown_until<=now()) AND (SELECT count(*) FROM tasks x WHERE x.account_id=a.id AND x.status='running' AND x.session_id IS DISTINCT FROM $4)<a.max_concurrency)`, app, *account, profile, id).Scan(&available)
	if err != nil {
		return err
	}
	if !available {
		return errSessionUnavailable
	}
	return nil
}

// sessions: Allocate an order number while holding the session row lock.
func nextSessionOrder(ctx context.Context, tx pgx.Tx, app, profile, sessionID, taskID string) error {
	if sessionID == "" {
		return nil
	}
	var sequence int64
	err := tx.QueryRow(ctx, `UPDATE sessions SET turn_seq=turn_seq+1,last_used_at=now() WHERE id=$1 AND application_id=$2 AND profile=$3 AND NOT delete_requested RETURNING turn_seq`, sessionID, app, profile).Scan(&sequence)
	if err != nil {
		return fmt.Errorf("session not found")
	}
	_, err = tx.Exec(ctx, `UPDATE tasks SET session_seq=$2 WHERE id=$1`, taskID, sequence)
	return err
}
