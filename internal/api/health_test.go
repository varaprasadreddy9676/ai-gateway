package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/varaprasadreddy9676/ai-gateway/internal/store"
)

func TestHealthzIsAlwaysOK(t *testing.T) {
	ts, _ := testServer(t)
	status, body := requestJSON(t, http.MethodGet, ts.URL+"/healthz", "", nil)
	if status != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("healthz status=%d body=%v", status, body)
	}
}

func TestReadyzPassesWithoutWorkerByDefault(t *testing.T) {
	ts, _ := testServer(t)
	status, body := requestJSON(t, http.MethodGet, ts.URL+"/readyz", "", nil)
	if status != http.StatusOK {
		t.Fatalf("readyz status=%d body=%v", status, body)
	}
	checks := body["checks"].(map[string]any)
	if checks["database"] != "ok" || checks["worker"] != "missing" {
		t.Fatalf("checks=%v", checks)
	}
}

func TestReadyzRequiresFreshWorkerWhenConfigured(t *testing.T) {
	t.Setenv("GW_READY_REQUIRE_WORKER", "true")
	ts, _ := testServer(t)

	status, body := requestJSON(t, http.MethodGet, ts.URL+"/readyz", "", nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("readyz without a worker status=%d body=%v", status, body)
	}
	if checks := body["checks"].(map[string]any); checks["worker"] != "missing" {
		t.Fatalf("checks=%v", checks)
	}

	if _, err := apiTestStore.DB.Exec(context.Background(), `INSERT INTO services_heartbeat(name,version,started_at,last_seen,detail) VALUES('worker','test',now(),now(),'online')`); err != nil {
		t.Fatal(err)
	}
	status, body = requestJSON(t, http.MethodGet, ts.URL+"/readyz", "", nil)
	if status != http.StatusOK {
		t.Fatalf("readyz with a fresh worker status=%d body=%v", status, body)
	}

	if _, err := apiTestStore.DB.Exec(context.Background(), `UPDATE services_heartbeat SET last_seen=now()-interval '2 minutes' WHERE name='worker'`); err != nil {
		t.Fatal(err)
	}
	status, body = requestJSON(t, http.MethodGet, ts.URL+"/readyz", "", nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("readyz with a stale worker status=%d body=%v", status, body)
	}
	if checks := body["checks"].(map[string]any); checks["worker"] != "stale" {
		t.Fatalf("checks=%v", checks)
	}
}

func TestReadyzFailsWhenTheDatabaseDoesNotAnswer(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://gw:gw@127.0.0.1:1/gw?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ts := httptest.NewServer((&Server{Store: &store.Store{DB: pool}}).Handler())
	defer ts.Close()
	status, body := requestJSON(t, http.MethodGet, ts.URL+"/readyz", "", nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("readyz with a dead database status=%d body=%v", status, body)
	}
	if checks := body["checks"].(map[string]any); checks["database"] != "error" {
		t.Fatalf("checks=%v", checks)
	}
}

func TestReadyzTimeoutIsShort(t *testing.T) {
	if readyCheckTimeout > 5*time.Second {
		t.Fatalf("readiness probe timeout %v is too long for a kubelet probe", readyCheckTimeout)
	}
}
