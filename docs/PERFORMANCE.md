# Scheduling and startup performance (#66)

## What exists
- **Image pre-pull:** a worker pulls the runner image (and the analysis image if configured) at startup in the background. A failure is logged and non-fatal.
- **On-demand pull:** if a task needs an image that is not present, the runner pulls it and records `cold_reason=image_pull` instead of failing the task. Layers are content-addressed and read-only.
- **Warm capacity (opt-in):** a bounded set of single-use containers is created ahead of time, so an eligible task skips container create and start. See the contract below. **Off by default.**
- **Measurements:** each task emits a `runner_started` event (`startup_ms`, `cold_reason`, `warm_capacity`). A worker exposes Prometheus series when `GW_WORKER_METRICS_LISTEN` is set (off by default, so it cannot collide with the API's metrics port):
  - `gw_task_queue_wait_seconds`, `gw_runner_startup_seconds{cold_reason}` (`none` for a normal cold start, `image_pull`, `warm_miss`; a warm start is the `none` series with single-digit-millisecond values);
  - `gw_warm_events_total{event}`: `hit`, `miss`, `created`, `create_failed`, `discarded_expired`, `discarded_unhealthy`, `discarded_shutdown`. Reuse rate is `hit / (hit + miss)`;
  - `gw_warm_idle_containers`, `gw_warm_idle_reserved_memory_bytes` (the memory *limit* of idle slots, an upper bound) and `gw_warm_idle_seconds_total` (the idle cost, in container-seconds).
- **Switches:** `GW_WARM_OPTIMIZATIONS=off` disables pre-pull, on-demand pull and warm capacity (a missing image then fails the task, as before). Warm capacity alone is off unless `GW_WARM_POOL_SIZE` is above zero.

## Warm capacity contract
A warm slot is a container created and started before any task needs it, running only `sleep`. A task for the same key starts its command inside it with `docker exec`, and the container is **destroyed when that task ends**. A slot is used at most once.

| Setting | Default | Meaning |
|---|---|---|
| `GW_WARM_POOL_SIZE` | `0` (off) | idle slots kept per key, 1-8 |
| `GW_WARM_POOL_MAX` | `8` | idle plus in-creation slots across all keys on this worker |
| `GW_WARM_IDLE_SECONDS` | `120` | an unused slot is destroyed after this long |

- **Isolation.** Nothing is reused: no writable layer, `/tmp`, process, environment, credential or output directory ever reaches a second task, because the container that held them is removed. The idle container holds no task data, no API key and no task environment; the command, environment and credential enter only through the exec. It has the same hardening as a cold container (read-only root filesystem, all capabilities dropped, `no-new-privileges`, pid/memory/CPU limits, `/tmp` tmpfs, user 1000). The bind directories (`/workspace`, `/out`) are created empty for the slot and removed with it.
- **Key.** A slot is offered only to a task with the same image, network, memory and CPU limits, **account state volume**, config directory and CLI directory. A different account's volume is a different key, so a slot never crosses an authorization boundary (`TestWarmDifferentAccountVolumeNeverSharesASlot`).
- **Eligibility.** Plain tasks: no host workspace, no isolated modes, no mounted workspaces, no analysis image, not interactive. Everything else takes the cold path, unchanged.
- **Never waits.** Taking a slot is non-blocking; a miss is an immediate cold start (`cold_reason=warm_miss`). Warm capacity can therefore only shorten a start. It never queues a task, and it takes nothing from queue admission, fairness or budget: those run before dispatch and are untouched. Replacements are created in the background after each eligible task, bounded by the pool size and `GW_WARM_POOL_MAX`.
- **Failure behaviour.** A slot that is expired or no longer running is discarded and the next slot or a cold start is used (`discarded_expired`, `discarded_unhealthy`). If a slot cannot be created the failure is logged and counted (`create_failed`) and tasks keep running cold. If an exec cannot be started the task fails like a cold start failure and the slot is still destroyed. Cancelling or timing out a warm task kills and removes its container. `CloseWarm` (called at worker shutdown) destroys all idle slots. A worker that dies leaves idle slots behind; they are removed by `SweepWarm`, run with the orphan cleanup, once they are older than the idle TTL plus an hour (an acquired slot is gone when its task ends, so only dead workers' slots are that old). A temp directory can remain if the worker was killed outright; it is named `gw-warm-*` under `GW_RUNNER_TMP_DIR`.
- **Locality.** The runner talks to one Docker daemon, so there is no placement choice. Image pre-pull is the locality mechanism. Placing a task by where an image or slot already is would only become meaningful with several Docker hosts, which this design does not have.

## Measured effect
`GW_WARM_BENCH=30 go test ./internal/runner -run WarmColdVersusWarm -v` runs the same workload (the deterministic fake CLI, no credentials, no network) 30 times with warm capacity off and then on, waiting for the replacement slot between warm tasks so each one is a hit. Measured on the development host (Docker Desktop on Windows; the test itself runs in a Linux container against the host daemon):

| | cold | warm |
|---|---|---|
| startup p50 / p95 | 225 ms / 276 ms | 5.1 ms / 7.4 ms |
| end-to-end p50 / p95 | 398 ms / 483 ms | 258 ms / 292 ms |
| idle slot memory in use | n/a | 2.1 MiB (limit reserved: 2048 MiB) |

These measure startup of an idle-cost-free fake CLI. A real provider CLI spends seconds to minutes in the model, so the end-to-end gain is the same ~140 ms and is small against that; warm capacity matters for short interactive tasks and for hosts where container creation is slow. Numbers from another host will differ. This is a single-host measurement with the arms run back to back, not a statistical study.

**When to enable it.** Idle cost is one container's resident memory (about 2 MiB here) per slot plus its reserved limit, for as long as it is idle. Enable it when interactive tasks are short relative to ~250 ms of startup and the same account sends them often enough that a slot is used before `GW_WARM_IDLE_SECONDS` expires: check `hit / (hit + miss)` and `gw_warm_idle_seconds_total` after a trial, and turn it off (`GW_WARM_POOL_SIZE=0`) if the reuse rate is low, since then every slot is created, idles and is destroyed for nothing. Do not size it above the number of simultaneous short tasks per account.

## Verification
Deterministic tests, no paid credentials, real Docker (skipped if unavailable): `internal/runner/warm_test.go`.
- a marker written to `/tmp` and `/out` by one execution, and an API key given to it, are absent in the next task, and the used container is gone and replaced;
- the idle container has no credential-like environment and the same hardening as a cold one;
- disabled mode creates no warm containers and takes the ordinary cold path;
- a different account volume never receives a slot; ineligible requests are rejected by `warmEligible`;
- an expired slot is reaped, a killed slot is discarded and the task still runs cold;
- eight concurrent tasks all succeed with no leaked state, with a mix of hits and misses; cancelling a warm task returns promptly and the pool keeps working; `CloseWarm` removes every idle container;
- `SweepWarm` removes only containers old enough that no pool can own them.

Not covered: a long-running mixed workload of interactive and batch jobs against real providers (the concurrency test shows tasks do not wait on the pool, not that a real queue stays fair), and several worker processes sharing one Docker host.
