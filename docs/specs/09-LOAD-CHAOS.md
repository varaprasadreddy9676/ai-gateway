# 9. Load, chaos and upgrade tests

Status: proposed. Priority: follow-up.

## Goal

Prove the gateway stays correct under concurrent multi-app load and failure, and that upgrades/
rollbacks preserve tasks, sessions and audit data. These tests are generic and use fake CLI runners
where a real provider is unnecessary.

## Scenarios

| Scenario | Load / fault | Pass criteria |
| --- | --- | --- |
| Concurrent apps | 20 apps × 10 tasks, mixed profiles | No cross-app task/result leakage; queue fair; p95 within budget |
| Worker crash | Kill one worker with running tasks | Tasks recover or fail cleanly; no duplicate successful result |
| Gateway restart | Restart `gw` during SSE/polling | Clients reconnect; tasks continue; no lost terminal status |
| DB restart | Restart Postgres | API recovers; tasks retry; migrations idempotent |
| Provider 429 | Fake CLI returns rate-limit errors | Cooldown/fallback; no hot loop; 429 to client only when necessary |
| Long task | Task > 120s | Async poll/SSE works; cancellation stops container |
| Disk pressure | Fill runner tmp/workspace | Task fails safely; no host fill; cleanup |
| Upgrade | Apply migration N→N+1, then rollback binary | No data loss; old binary still reads schema |
| Backup/restore | Restore DB + account volumes | Tasks/keys/profiles/audit intact; workers start |
| Webhook storm | 10k events, endpoint down | Bounded retries, no memory/queue blowup; dead letters |

## Harness

- `scripts/load.sh` (or Go test) starts an isolated Compose project with a fake CLI and a disposable
  Postgres; never touches the live stack.
- Fake CLI supports configurable delay, failure, rate limit, output size, cancellation.
- Metrics scraped and summarized; fail thresholds:
  - zero duplicate successful tasks per idempotency key,
  - no cross-app reads,
  - queue depth bounded,
  - process RSS below a configured cap,
  - all terminal tasks have a terminal event/webhook.
- Chaos tests run in CI nightly, not on every PR; a short smoke version runs per PR.

## Frontend

No new screen. The Observability tab is the dashboard for these runs; tests can assert it renders
the seeded metrics.

## Tests / deliverables

```text
test/load/            scenario definitions and fake CLI
scripts/load.sh       isolated runner
docs/RELIABILITY.md   results, limits, how to reproduce
```

## Non-goals

- Benchmarking real provider latency.
- Production chaos without an explicit maintenance window.
