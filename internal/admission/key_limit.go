package admission

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// RowQuerier is satisfied by both *pgxpool.Pool and pgx.Tx.
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// KeyRateLimitError means an application key exceeded its per-minute request limit.
type KeyRateLimitError struct {
	Limit      int
	RetryAfter time.Duration
}

func (e *KeyRateLimitError) Error() string {
	return "application key rate limit exceeded"
}

// AdmitKey increments the key's current-minute counter and rejects once the limit is reached.
// A limit of 0 disables the check. The conditional upsert makes concurrent requests safe; the
// window row is retained even when the request is later rejected so the count cannot be gamed.
func AdmitKey(ctx context.Context, db RowQuerier, keyID string, limit int) error {
	if keyID == "" || limit <= 0 {
		return nil
	}
	var count int
	err := db.QueryRow(ctx, `INSERT INTO app_key_windows(key_id, window_start, count)
		VALUES($1, date_trunc('minute', now()), 1)
		ON CONFLICT (key_id, window_start) DO UPDATE
		SET count = app_key_windows.count + 1
		WHERE app_key_windows.count < $2
		RETURNING count`, keyID, limit).Scan(&count)
	if errors.Is(err, pgx.ErrNoRows) {
		now := time.Now()
		return &KeyRateLimitError{Limit: limit, RetryAfter: now.Truncate(time.Minute).Add(time.Minute).Sub(now)}
	}
	return err
}
