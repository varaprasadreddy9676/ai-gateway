package tasks_test

import (
	"context"
	"os"
	"testing"

	"github.com/varaprasadreddy9676/ai-gateway/internal/tasks"
)

func TestLeaderElectorMutualExclusionAndFailover(t *testing.T) {
	if testDB == nil {
		t.Skip("PostgreSQL via Docker is unavailable")
	}
	ctx := context.Background()

	e1 := tasks.NewLeaderElector(testDB, true)
	e2 := tasks.NewLeaderElector(testDB, true)
	disabled := tasks.NewLeaderElector(testDB, false)
	defer e1.Release(ctx)
	defer e2.Release(ctx)

	if disabled.TryAcquire(ctx) {
		t.Fatal("disabled elector should never become leader")
	}
	if !e1.TryAcquire(ctx) || !e1.IsLeader() {
		t.Fatal("first elector failed to acquire maintenance lock")
	}
	if e2.TryAcquire(ctx) || e2.IsLeader() {
		t.Fatal("second elector should not acquire lock while first holds it")
	}

	// Release triggers immediate failover to e2.
	e1.Release(ctx)
	if e1.IsLeader() {
		t.Fatal("released elector should no longer report leader")
	}
	if !e2.TryAcquire(ctx) || !e2.IsLeader() {
		t.Fatal("second elector failed to take leadership after release")
	}
}

func TestWorkerRoleAndLeaderFlags(t *testing.T) {
	prevRole, prevLeader := os.Getenv("GW_WORKER_ROLE"), os.Getenv("GW_MAINTENANCE_LEADER")
	t.Cleanup(func() {
		_ = os.Setenv("GW_WORKER_ROLE", prevRole)
		_ = os.Setenv("GW_MAINTENANCE_LEADER", prevLeader)
	})

	_ = os.Setenv("GW_WORKER_ROLE", "tasks")
	_ = os.Setenv("GW_MAINTENANCE_LEADER", "true")
	if role := tasks.WorkerRole(); role != "tasks" || tasks.MaintenanceLeaderEnabled(role) {
		t.Fatalf("tasks role should disable maintenance leader, got role=%s", role)
	}

	_ = os.Setenv("GW_WORKER_ROLE", "maintenance")
	if role := tasks.WorkerRole(); role != "maintenance" || !tasks.MaintenanceLeaderEnabled(role) {
		t.Fatalf("maintenance role should allow leader, got role=%s", role)
	}
}
