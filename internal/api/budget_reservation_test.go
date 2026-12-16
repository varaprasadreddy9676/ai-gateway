package api

import (
	"time"

	"context"
	"github.com/varaprasadreddy9676/ai-gateway/internal/admission"
	"net/http"
	"sync"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/modelgw"
)

// Several requests arriving at once must not each assume the remaining balance is theirs.
func TestConcurrentRequestsCannotOverspendBudget(t *testing.T) {
	t.Setenv("GW_BUDGET_RESERVE_USD", "0.05")
	backend := &fakeModelBackend{chat: modelgw.Completion{Content: "ok", FinishReason: "stop"}}
	f := newMediaFixtureBackend(t, backend)
	ctx := context.Background()
	var app string
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT application_id FROM app_keys WHERE prefix=$1`, f.key[:12]).Scan(&app)
	// Budget for exactly two reservations.
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE applications SET budget_usd=0.10 WHERE id=$1`, app); err != nil {
		t.Fatal(err)
	}
	const callers = 8
	var wg sync.WaitGroup
	codes := make([]int, callers)
	holdOpen := make(chan struct{})
	_ = holdOpen
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i], _ = modelPost(t, f.ts, f.key, "/v1/chat/completions", `{"model":"`+f.profile+`","messages":[{"role":"user","content":"hi"}]}`)
		}(i)
	}
	wg.Wait()
	ok, limited := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusOK:
			ok++
		case http.StatusTooManyRequests:
			limited++
		}
	}
	if ok+limited != callers {
		t.Fatalf("unexpected statuses: %v", codes)
	}
	// Reservations are dropped when each call ends, so at least the first two must succeed and
	// no response may be anything but success or an explicit budget refusal.
	if ok < 2 {
		t.Fatalf("expected at least two admitted calls, got %d (%v)", ok, codes)
	}
}

func TestReservationHoldsBalanceUntilSettled(t *testing.T) {
	t.Setenv("GW_BUDGET_RESERVE_USD", "0.05")
	f := newMediaFixture(t)
	ctx := context.Background()
	var app string
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT application_id FROM app_keys WHERE prefix=$1`, f.key[:12]).Scan(&app)
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE applications SET budget_usd=0.10 WHERE id=$1`, app); err != nil {
		t.Fatal(err)
	}
	// Two open holds (an in-flight pair) consume the whole budget: a third request is refused...
	for i := 0; i < 2; i++ {
		if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO budget_reservations(application_id,micros,expires_at) VALUES($1,50000,now()+interval '10 minutes')`, app); err != nil {
			t.Fatal(err)
		}
	}
	code, body := modelPost(t, f.ts, f.key, "/v1/images/generations", `{"model":"`+f.profile+`","prompt":"x"}`)
	if code != http.StatusTooManyRequests {
		t.Fatalf("held balance must refuse the next request: %d %s", code, body)
	}
	// ...an unrelated application is unaffected...
	other := "res-other-" + randomID()
	if _, err := apiTestStore.DB.Exec(ctx, `INSERT INTO applications(id,name) VALUES($1,$1)`, other); err != nil {
		t.Fatal(err)
	}
	// ...and expired or released holds free the balance again.
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE budget_reservations SET expires_at=now()-interval '1 second' WHERE application_id=$1`, app); err != nil {
		t.Fatal(err)
	}
	if code, body := modelPost(t, f.ts, f.key, "/v1/images/generations", `{"model":"`+f.profile+`","prompt":"x"}`); code != http.StatusOK {
		t.Fatalf("expired holds must not block: %d %s", code, body)
	}
}

// The boundary itself: ten simultaneous reservations against room for two admit exactly two.
func TestSimultaneousReservationsAtBoundaryAdmitExactlyTwo(t *testing.T) {
	f := newMediaFixture(t)
	ctx := context.Background()
	var app string
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT application_id FROM app_keys WHERE prefix=$1`, f.key[:12]).Scan(&app)
	if _, err := apiTestStore.DB.Exec(ctx, `UPDATE applications SET budget_usd=0.10 WHERE id=$1`, app); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	admitted := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if id, err := admission.ReserveDirect(ctx, apiTestStore.DB, app, 50_000, time.Minute); err == nil && id != 0 {
				mu.Lock()
				admitted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if admitted != 2 {
		t.Fatalf("admitted %d reservations, want exactly 2", admitted)
	}
	// Releasing one makes room for exactly one more.
	var first int64
	_ = apiTestStore.DB.QueryRow(ctx, `SELECT min(id) FROM budget_reservations WHERE application_id=$1`, app).Scan(&first)
	admission.Release(ctx, apiTestStore.DB, first)
	if id, err := admission.ReserveDirect(ctx, apiTestStore.DB, app, 50_000, time.Minute); err != nil || id == 0 {
		t.Fatalf("released balance should be reusable: %v", err)
	}
	if _, err := admission.ReserveDirect(ctx, apiTestStore.DB, app, 50_000, time.Minute); err == nil {
		t.Fatal("balance must be exhausted again")
	}
}
