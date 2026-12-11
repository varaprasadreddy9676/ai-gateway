# Load, Chaos, and Upgrade Reliability

`test/load/` and `scripts/load.sh` verify gateway behavior under concurrent multi-app load, downstream 429 rate-limit spikes, webhook delivery storms, worker leader failover, process restarts, and schema upgrades/rollback compatibility.

All tests run against isolated ephemeral containers (`postgres:17` or a dedicated `gw-load` Compose project) and never mutate a live gateway stack.

## Scenarios Covered

| Scenario | Implementation | Pass Criteria |
| --- | --- | --- |
| Concurrent multi-app traffic | `TestLoadConcurrentApps` | 20 apps × 10+ concurrent tasks with 0 errors, 0 cross-app data leakage, p95 < 5000 ms, and exact counts reflected in `/admin/v1/observability/{summary,breakdown}`. |
| Provider 429 cooldown & failover | `TestLoadProviderRateLimitFailover` | 429 marks primary account in cooldown (`cooldown_until > now()`), failing over immediately to healthy secondary account without hot-looping. |
| Webhook storm & dead letters | `TestLoadWebhookStorm` | 250+ (configurable up to 10,000 via `GW_LOAD_WEBHOOK_EVENTS`) concurrent deliveries: `503` enters `retry` with monotonic backoff, `400` transitions directly to `dead`, heap < 256 MiB. |
| Worker leader & gateway restart | `TestChaosWorkerLeaderAndGatewayRestart` | Advisory-lock takeover after primary worker release; client polling before and after `gw` restart observes preserved terminal status and result. |
| Schema upgrade & rollback read | `TestUpgradeMigrationsAndRollbackSafety` | Upgrades `038 -> 039`, verifies idempotent re-run, preserves seeded tasks/accounts/audit entries, and confirms `N-1`-era queries continue reading rows. |
| Compose worker & gateway restart | `GW_LOAD_COMPOSE=1 ./scripts/load.sh` | Boots isolated `gw-load` Compose stack, restarts `gw-worker` and `gw`, verifies `/healthz`, `/readyz`, and `/admin/v1/observability/summary`. |

## Running

```sh
# Fast isolated load, chaos, and upgrade test suite
./scripts/load.sh

# Extended nightly stress thresholds (e.g., 10,000 webhook storm + full Compose bounce)
GW_LOAD_MODE=full GW_LOAD_WEBHOOK_EVENTS=10000 GW_LOAD_COMPOSE=1 ./scripts/load.sh
```

Observing live metrics during load runs: open **Admin Console → System → Observability** (backed by `/admin/v1/observability/summary`, `/series`, and `/breakdown`).
