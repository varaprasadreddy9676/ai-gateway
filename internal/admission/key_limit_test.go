package admission

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type fakeRow struct {
	count int
	err   error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	*(dest[0].(*int)) = r.count
	return nil
}

type fakeQuerier struct{ row pgx.Row }

func (q fakeQuerier) QueryRow(context.Context, string, ...any) pgx.Row { return q.row }

func TestAdmitKey(t *testing.T) {
	if err := AdmitKey(context.Background(), nil, "", 10); err != nil {
		t.Fatalf("no key: %v", err)
	}
	if err := AdmitKey(context.Background(), nil, "key", 0); err != nil {
		t.Fatalf("unlimited: %v", err)
	}
	if err := AdmitKey(context.Background(), fakeQuerier{fakeRow{count: 1}}, "key", 2); err != nil {
		t.Fatalf("under limit: %v", err)
	}
	err := AdmitKey(context.Background(), fakeQuerier{fakeRow{err: pgx.ErrNoRows}}, "key", 2)
	var limited *KeyRateLimitError
	if !errors.As(err, &limited) || limited.Limit != 2 || limited.RetryAfter <= 0 || limited.RetryAfter > time.Minute {
		t.Fatalf("limit error = %v", err)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("limit error leaked pgx.ErrNoRows")
	}
	boom := errors.New("database down")
	if err := AdmitKey(context.Background(), fakeQuerier{fakeRow{err: boom}}, "key", 2); !errors.Is(err, boom) {
		t.Fatalf("database error = %v", err)
	}
}
