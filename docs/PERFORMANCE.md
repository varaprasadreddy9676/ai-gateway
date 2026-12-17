# Scheduling and startup performance (#66)

## What exists
- **Image pre-pull:** a worker pulls the runner image (and the analysis image if configured) at startup in the background. A failure is logged and non-fatal.
- **On-demand pull:** if a task needs an image that is not present, the runner pulls it and records `cold_reason=image_pull` instead of failing the task. Layers are content-addressed and read-only, so nothing mutable is shared between tasks.
- **Measurements:** each task emits a `runner_started` event (`startup_ms`, `cold_reason`, `warm_capacity:false`). Prometheus histograms `gw_task_queue_wait_seconds` and `gw_runner_startup_seconds{cold_reason}` are exposed by a worker when `GW_WORKER_METRICS_LISTEN` is set (off by default, so it cannot collide with the API's metrics port).
- **Switch:** `GW_WARM_OPTIMIZATIONS=off` disables pre-pull and on-demand pull (the previous behaviour: a missing image fails the task).

## What does not exist (and why)
- **Warm capacity (pre-started containers) is not implemented.** A container's mounts, environment, network and credentials are fixed when it is created, and all of those are per task, so a pre-started container cannot be handed a task without reuse of writable layers or credentials, which this design must never do. The safe version would pre-create nothing and only keep images and read-only layers warm, which is what pre-pull does. Reuse metrics, idle cost and discard-on-unconfirmed-cleanup therefore do not apply and are not reported; `warm_capacity` is always false.
- **Locality-aware placement is not implemented:** the runner talks to one Docker daemon, so there is no placement choice to make. Fairness, budget and policy are enforced before dispatch as before; nothing here reorders them.
- **Idle cost and cold-fallback counters** beyond `cold_reason` are not collected.

## Verification status
Unit tests cover the switch, the observers, the metric series and the image-present / image-missing paths against a real Docker daemon (skipped if unavailable). No benchmark of startup improvement has been run, so no latency claim is made; see #46.
