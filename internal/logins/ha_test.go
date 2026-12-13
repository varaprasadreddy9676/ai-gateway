package logins

import (
	"context"
	"testing"
	"time"
)

func TestHALoginLeasePreventsPrematureRecovery(t *testing.T) {
	// No competing recovery loop. SKIP LOCKED may otherwise defer this session.
	if !dockerAvailable || testStore == nil {
		t.Skip("Docker daemon or PostgreSQL unavailable")
	}
	s, err := New(testStore)
	if err != nil {
		t.Fatal(err)
	}
	id := seedAccount(t, "codex", "subscription")

	// Simulate worker-a holding an active lease on a pending login session.
	if _, err := testStore.DB.Exec(context.Background(),
		`INSERT INTO login_sessions(id, account_id, status, owner_worker, lease_until, owner_heartbeat)
		 VALUES('live-lease-sess', $1, 'waiting_for_user', 'worker-a', now() + interval '60 seconds', now())`,
		id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = testStore.DB.Exec(context.Background(), `DELETE FROM login_sessions WHERE id IN ('live-lease-sess', 'expired-lease-sess')`)
	})

	// Worker-b starts up and runs RecoverExpired: live worker-a session MUST stay untouched.
	workerB := NewWorker(s, dockerClient)
	workerB.WorkerID = "worker-b"
	if err := workerB.RecoverExpired(context.Background()); err != nil {
		t.Fatal(err)
	}
	v, err := s.Get(context.Background(), "live-lease-sess")
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "waiting_for_user" {
		t.Fatalf("expected live leased session to stay waiting_for_user, got %s", v.Status)
	}

	// Simulate lease expiry on another session: RecoverExpired expires it safely.
	if _, err := testStore.DB.Exec(context.Background(),
		`INSERT INTO login_sessions(id, account_id, status, owner_worker, lease_until, owner_heartbeat)
		 VALUES('expired-lease-sess', $1, 'pending', 'worker-dead', now() - interval '10 seconds', now() - interval '40 seconds')`,
		id); err != nil {
		t.Fatal(err)
	}
	if err := workerB.RecoverExpired(context.Background()); err != nil {
		t.Fatal(err)
	}
	exp, err := s.Get(context.Background(), "expired-lease-sess")
	if err != nil {
		t.Fatal(err)
	}
	if exp.Status != "expired" {
		t.Fatalf("expected expired leased session to become expired, got %s", exp.Status)
	}
}

func TestWorkerHeartbeatUpsertAndOffline(t *testing.T) {
	s := service(t)
	w := NewWorker(s, workers[s].Docker)
	w.WorkerID = "test-ha-worker-1"
	w.Role = "tasks"
	w.IsLeader = func() bool { return false }
	w.RunningTasksCount = func() int { return 2 }

	started := time.Now().Add(-time.Minute)
	if err := w.heartbeat(context.Background(), "worker", "v1.0.0", started, "online"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = testStore.DB.Exec(context.Background(), `DELETE FROM worker_heartbeats WHERE worker_id=$1`, w.WorkerID)
	})

	var role, detail string
	var leader bool
	var running int
	if err := testStore.DB.QueryRow(context.Background(),
		`SELECT role, leader, running_tasks, detail FROM worker_heartbeats WHERE worker_id=$1`, w.WorkerID).
		Scan(&role, &leader, &running, &detail); err != nil {
		t.Fatal(err)
	}
	if role != "tasks" || leader || running != 2 || detail != "online" {
		t.Fatalf("unexpected row: role=%s leader=%v running=%d detail=%s", role, leader, running, detail)
	}

	if err := w.MarkOffline(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := testStore.DB.QueryRow(context.Background(),
		`SELECT detail, running_tasks FROM worker_heartbeats WHERE worker_id=$1`, w.WorkerID).
		Scan(&detail, &running); err != nil {
		t.Fatal(err)
	}
	if detail != "offline" || running != 0 {
		t.Fatalf("expected offline/0, got detail=%s running=%d", detail, running)
	}
}
