package tasks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
)

const maintenanceLockKey = "gw:maintenance"

// WorkerID returns a stable per-process worker identifier from GW_WORKER_ID or
// `<hostname>-<random>`.
func WorkerID() string {
	if id := strings.TrimSpace(os.Getenv("GW_WORKER_ID")); id != "" {
		return id
	}
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "worker"
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	return host + "-" + hex.EncodeToString(b[:])
}

// WorkerRole returns the worker role from GW_WORKER_ROLE (`all`, `tasks`, `maintenance`).
func WorkerRole() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GW_WORKER_ROLE"))) {
	case "tasks":
		return "tasks"
	case "maintenance":
		return "maintenance"
	default:
		return "all"
	}
}

// MaintenanceLeaderEnabled reports whether this worker participates in maintenance
// leader election based on GW_MAINTENANCE_LEADER and GW_WORKER_ROLE.
func MaintenanceLeaderEnabled(role string) bool {
	if role == "tasks" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GW_MAINTENANCE_LEADER"))) {
	case "0", "false", "no", "off":
		return false
	}
	return true
}

// LeaderElector holds a dedicated PostgreSQL session connection to acquire and keep
// the cluster-wide `gw:maintenance` advisory lock.
type LeaderElector struct {
	db      *pgxpool.Pool
	enabled bool
	conn    *pgxpool.Conn
	leader  atomic.Bool
}

// NewLeaderElector builds a leader elector over db.
func NewLeaderElector(db *pgxpool.Pool, enabled bool) *LeaderElector {
	return &LeaderElector{db: db, enabled: enabled}
}

// IsLeader reports whether this process currently holds the maintenance advisory lock.
func (e *LeaderElector) IsLeader() bool {
	if e == nil || !e.enabled {
		return false
	}
	return e.leader.Load()
}

// TryAcquire attempts to acquire (or confirm) the advisory lock on a dedicated connection.
func (e *LeaderElector) TryAcquire(ctx context.Context) bool {
	if e == nil || !e.enabled || e.db == nil {
		return false
	}
	if e.conn != nil {
		var stillOK bool
		if err := e.conn.QueryRow(ctx, `SELECT true`).Scan(&stillOK); err == nil && stillOK {
			e.leader.Store(true)
			return true
		}
		e.releaseConn(context.Background())
	}
	conn, err := e.db.Acquire(ctx)
	if err != nil {
		e.leader.Store(false)
		return false
	}
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, maintenanceLockKey).Scan(&locked); err != nil || !locked {
		conn.Release()
		e.leader.Store(false)
		return false
	}
	e.conn = conn
	e.leader.Store(true)
	slog.Info("acquired maintenance leadership")
	return true
}

// Release unlocks the advisory lock and releases the dedicated connection.
func (e *LeaderElector) Release(ctx context.Context) {
	if e == nil {
		return
	}
	e.releaseConn(ctx)
}

func (e *LeaderElector) releaseConn(ctx context.Context) {
	wasLeader := e.leader.Swap(false)
	if e.conn == nil {
		return
	}
	_, _ = e.conn.Exec(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, maintenanceLockKey)
	e.conn.Release()
	e.conn = nil
	if wasLeader {
		slog.Info("released maintenance leadership")
	}
}

// ActiveCount returns the number of task executions currently running inside this worker.
func (w *Worker) ActiveCount() int {
	if w == nil {
		return 0
	}
	n := 0
	w.active.Range(func(_, _ any) bool {
		n++
		return true
	})
	return n
}

// ClientInitialized reports whether the River task client was started in this worker.
func (w *Worker) ClientInitialized() bool {
	return w != nil && w.client != nil
}

// DB exposes the backing pool for maintenance cleanup tasks.
func (w *Worker) DB() *pgxpool.Pool {
	if w == nil {
		return nil
	}
	return w.db
}
