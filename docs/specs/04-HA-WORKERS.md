# 4. High-availability workers

Status: proposed. Priority: first delivery.

## Goal

Run more than one `gw-worker` safely, survive a worker crash, and never expire or duplicate work owned
by a live worker. HTTP `gw` replicas remain stateless and can scale independently.

## Current risk

The login worker recovers by expiring `pending`/`waiting_for_user` sessions at startup. With multiple
workers, one starting worker can expire another worker's active login. Health/model refresh and
cleanup schedules also assume one worker. Task claims themselves are fenced by attempt/status and are
safe; the singleton assumptions are around login, recovery and schedules.

## Roles and configuration

| Component | Scale | Notes |
| --- | --- | --- |
| `gw` | N | HTTP/admin/SSE; no local task state. |
| `gw-worker` | N | River task workers; each has a stable worker ID. |
| Login executor | N, one owner per session | DB lease per login session; not global. |
| Singleton schedules | 1 leader | Cleanup, stale-login recovery, model refresh, health schedule. |

| Env | Default | Meaning |
| --- | --- | --- |
| `GW_WORKER_ID` | hostname + random suffix | Stable per process; recorded on leases. |
| `GW_WORKER_ROLE` | `all` | `all`, `tasks`, `maintenance`; allows dedicated workers. |
| `GW_MAINTENANCE_LEADER` | `true` | Participate in maintenance leader election. |
| `GW_LOGIN_LEASE_SECONDS` | `90` | Login session owner lease. |
| `GW_LOGIN_HEARTBEAT_SECONDS` | `20` | Heartbeat interval; must be < lease/2. |

## Login leases

Add to `login_sessions`:

```sql
ALTER TABLE login_sessions ADD COLUMN owner_worker text NOT NULL DEFAULT '';
ALTER TABLE login_sessions ADD COLUMN lease_until timestamptz;
ALTER TABLE login_sessions ADD COLUMN owner_heartbeat timestamptz;
```

Claim:

```sql
UPDATE login_sessions
SET status='pending', owner_worker=$worker, lease_until=now()+make_interval(secs=>$lease),
    owner_heartbeat=now()
WHERE id=$id AND status='requested' AND cancel_requested=false
RETURNING id;
```

Heartbeat every `GW_LOGIN_HEARTBEAT_SECONDS` only while `owner_worker=$worker` and status pending/
waiting_for_user. If the update affects 0 rows, the worker lost ownership: stop the container, stop
reading input and do not write a result.

Recovery:

- A worker starting up must **not** expire all pending sessions.
- Recover only sessions whose `lease_until < now()` (or `owner_worker=''` legacy rows), inside a
  transaction that sets `status='expired'`, clears owner and removes the container id.
- Stop/remove the container only when this worker owns the expired row or the container is clearly
  owned by the stale worker.
- A live session's lease is refreshed; `recover` leaves it alone.

Login input and cancellation must also require ownership or `cancel_requested`; cancellation can set
`cancel_requested=true` regardless of owner, and the owner performs the stop.

## Leader election

Use PostgreSQL advisory locks in a dedicated connection:

```text
pg_try_advisory_lock(hashtext('gw:maintenance'))
```

- The leader runs: stale-login recovery, orphan/container cleanup, history retention, model refresh
  schedule, account health schedule.
- Followers do not run these loops; they still process task and login work.
- On leader loss (connection close), another worker acquires the lock within one heartbeat.
- Expose leader status via `services_heartbeat` and logs.
- The lock is per-cluster (same database). Do not use a process-local mutex alone.

Alternatively, use `lease` rows with owner/expiry; advisory locks are preferred for simplicity.

## Task recovery

Existing attempt fencing stays. Review `RemoveOrphans`/`CleanupFiles` so a worker only removes
containers/files it owns or whose task attempt is stale; add `gw.instance`/`gw.attempt` label checks.
The worker must not remove a running container owned by another worker.

## Services heartbeat

`services_heartbeat` already records worker/started/last_seen/detail. Add `worker_id`, `role`,
`leader` or derive from heartbeat rows. The console uses per-worker rows instead of one `worker` row.

## Frontend

System → Services:

- One row per worker instance: worker ID, role, version, started, last heartbeat, age, leader badge,
  running tasks, status (`online`, `stale`, `offline`).
- Aggregate header: online/stale/offline, leader ID, queue depth, oldest queued task.
- Stale threshold: `max(3 × heartbeat interval, 45s)`.
- No controls for worker shutdown from the UI in v1; a read-only view.
- Empty state if no heartbeat rows.

Type additions:

```ts
type WorkerRow = {
  worker_id: string;
  role: 'all' | 'tasks' | 'maintenance';
  version: string;
  started_at: string;
  last_seen: string;
  age_seconds: number;
  leader: boolean;
  status: 'online' | 'stale' | 'offline';
  running_tasks: number;
};
```

## Tests

- Two workers: both claim distinct tasks; no duplicate execution.
- Worker A owns a login; start worker B; B's recovery does not expire A's session.
- Kill A; after lease expiry B expires the session and removes its container.
- Maintenance leader failover: lock release; only one model-refresh/cleanup run per interval.
- Task recovery with two workers; worker B does not remove A's container.
- Graceful shutdown releases leases/lock.

## Rollout

1. Add worker ID/leasers and startup recovery guard.
2. Start two workers in a staging Compose project; run login + task recovery tests.
3. Make maintenance schedules leader-only.
4. Update Services UI.
5. Load test with N workers.

## Non-goals

- Active-active Docker daemons or multi-region scheduling.
- Exactly-once side effects outside the database (webhooks remain at-least-once with idempotency).
