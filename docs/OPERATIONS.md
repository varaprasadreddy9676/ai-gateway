# Operations

What a deployment needs to know about probes, shutdown, logs and data retention.

## Liveness and readiness

Both endpoints are unauthenticated, outside `/v1` and `/admin/v1`, and never logged.

| Endpoint | Answers | Behaviour |
| --- | --- | --- |
| `GET /healthz` | Is the process up? | Always `200 {"status":"ok"}`. It touches no dependency, so a database blip does not restart the container. |
| `GET /readyz` | Can this process serve traffic? | `200` when PostgreSQL answers within 2s, otherwise `503`. |

`/readyz` also reports the worker heartbeat:

```json
{"status":"ok","checks":{"database":"ok","worker":"ok"}}
```

`worker` is `ok` (heartbeat within 60s), `stale` (older) or `missing` (never seen). It only
changes the status code when `GW_READY_REQUIRE_WORKER` is set, because a gateway that serves
only model-engine accounts is fully usable without a worker.

```sh
curl -fsS http://localhost:8080/readyz
```

Docker Compose probes `/readyz` and waits for it before reporting the service healthy.

## Shutdown

On `SIGTERM` (or `SIGINT`) both processes stop accepting work and drain:

- **`gw`**: stops accepting connections, waits for in-flight requests (including SSE streams
  and long polls) until `GW_SHUTDOWN_TIMEOUT`, then closes them. Set Compose
  `stop_grace_period` (default here: 30s) above that timeout so Docker does not send `SIGKILL`
  first.
- **`gw-worker`**: stops fetching jobs and waits for running jobs until the same timeout. A task
  that is still running when the process exits is re-queued by the next worker once its
  heartbeat is older than 30s, unless it has used its three attempts.

`GW_SHUTDOWN_TIMEOUT` defaults to `20s`; invalid values fall back to the default.

## Logging

One line per request, plus operational events, on stderr.

| Variable | Default | Values |
| --- | --- | --- |
| `GW_LOG_FORMAT` | `json` when `GW_ENV` is `production`/`prod`, else `text` | `json`, `text` |
| `GW_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `GW_LOG_STREAM_LEVEL` | `warn` | Minimum level persisted for the console log view |
| `GW_LOG_RETENTION` | `24h` | How long persisted log rows are kept; `0` disables pruning |

Request log fields: `method`, `path`, `status`, `duration_ms`, `request_id`. The same
`X-Request-ID` is returned to the client, so a report can be matched to a log line.

`/healthz` and `/readyz` are not logged, so probe traffic does not bury real requests. The
standard library logger is bridged into the structured logger; older call sites still emit one
structured line. Panics are logged with a stack and returned to the client as the standard
`500 internal` envelope, without the panic value.

### Console log stream

Both `gw serve` and `gw-worker` copy structured records into `log_events` with a **bounded,
non-blocking queue**. A full queue drops records rather than slowing a request; the complete log
is always on stderr. Only records at or above `GW_LOG_STREAM_LEVEL` (default `warn`) are persisted,
because request logs are INFO and would otherwise dominate the table. Set it to `info` briefly when
debugging, with a short `GW_LOG_RETENTION`.

Admins read them with `GET /admin/v1/logs` or stream new records with
`GET /admin/v1/logs/stream` (SSE, optional `service`/`level` filters). The console can use the stream
and fall back to polling `after=<last id>`.

### Per-key rate limits

Each application key can set `rate_limit_per_minute` (default `0`, unlimited). The gateway counts
every task submission, chat completion, embeddings, image generation and transcription call that
presents the key in a fixed one-minute window; over the limit it returns `429 rate_limited` with
`error.details.retry_after_seconds` and a `Retry-After` header. Requests that are rejected do not
increase the counter beyond the limit, so retrying cannot raise the quota before the window rolls. Counters live in `app_key_windows` and
are pruned hourly by the worker. Rotate a key and set a limit when handing it to a separate team,
so one leaked key cannot use the whole application's concurrency or budget.

## Admission and queue priority

Each application can cap its own queued plus running tasks with `max_inflight`. `0` inherits
`GW_APP_MAX_INFLIGHT`, and `0` there means unlimited, which is the default so an existing
install behaves as before. At the cap, task and chat submissions return `429 rate_limited` with
`Retry-After: 5` and the limit in `error.details`. An idempotent replay still returns the
original task. Set the cap together with priority:

- `priority` `1` (highest) to `4` (lowest) is the River job priority. When workers are free,
  higher-priority jobs are fetched first, so interactive apps can use `1` and batch clients
  `3` or `4`.
- Priority does not pre-empt a running task, and a high-priority application with no
  `max_inflight` can still starve others. Configure both.

| Variable | Default | Effect |
| --- | --- | --- |
| `GW_APP_MAX_INFLIGHT` | `0` (unlimited) | Default per-application in-flight cap when the application's own `max_inflight` is `0`. |
| `GW_TASK_WORKERS` | `4` | Concurrent tasks per worker process (1-10000). Raise it with the worker's CPU and memory budget. |
| `GW_RUNNER_IMAGE` | `gw-runner:dev` (Compose) | Image for agent task containers; must contain the CLI binaries you use. |
| `GW_CLI_DIR` | empty (off) | Host directory of Linux CLI binaries, mounted read-only at `/opt/gw/cli` in task containers. |
| `GW_AGENT_NETWORK` | `gw-agents` | Docker network for CLI accounts that need provider access. |
| `GW_AGENT_BRIDGE` | `gw-agents-br` for the default network | Stable host bridge interface guarded by the private-network egress firewall. |
| `GW_LOGIN_PIDS_LIMIT` | `512` | PID/thread limit for the interactive sign-in container. Node CLIs need far more than 64. |
| `GW_TASK_PIDS_LIMIT` | `1024` | PID/thread limit for task containers. |
| `GW_WEBHOOK_ALLOW_PRIVATE` | off | Allow `http` and private/loopback webhook targets. Leave off unless the receiver is on the same private network. |

### Agent private-network egress

Subscription-backed agents need public egress, but must not inherit access to services on the
gateway host's private networks. The gateway creates the `gw-agents` bridge with a stable
`gw-agents-br` host interface. Before starting a worker, install and enable the host firewall
unit in [deploy/host](../deploy/host/README.md). It blocks private, loopback, link-local and
special-use IPv4 destinations in `DOCKER-USER` while leaving public provider access available.
If `GW_AGENT_NETWORK` or `GW_AGENT_BRIDGE` is customized, configure the firewall service with
the matching bridge interface. Existing agent networks created before the stable interface
option must be drained and recreated; the worker now refuses an unguarded existing bridge.

Verify both `systemctl is-active ai-gateway-agent-egress.service` and
`sudo /usr/local/sbin/ai-gateway-agent-egress-firewall check` after deployment and after
host/network maintenance. This limits private-network reachability; it does not prevent an
agent from sending data to a public internet endpoint.

## Webhooks

When an application has a webhook URL, terminal task events go to a separate `webhooks` queue
(two workers) and are delivered with HMAC signatures. Transport errors, `429` and `5xx` retry up
to five times; other `4xx` responses stop. The receiver should be idempotent on `task_id` and
`event`. See [API.md](API.md#webhooks) for the payload and headers.

## Workspace mounts

Agent tasks can mount a host directory at `/workspace` instead of copying files in.

| Variable | Default | Effect |
| --- | --- | --- |
| `GW_WORKSPACE_ROOT` | empty (off) | Root for read-only workspace mounts. |
| `GW_WORKSPACE_RW_ROOT` | empty (writes off) | Root for writable mounts; requires `allow_workspace_writes` on the application. |
| `GW_WORKSPACE_COPY_MAX_BYTES` | `2147483648` (2 GiB) | Largest workspace tree that copy mode will duplicate. |

Set the same absolute host path on the host, in `gw` (read-only is enough) and in `gw-worker`
(read-write for the writable root), because the worker passes bind sources to the Docker daemon.
Directories must be readable by UID 1000, and writable by it for writable mounts. A read
request falls back from the read-only root to the writable root; a writable request resolves
only under the writable root. Treat the writable root as disposable working copies, not as a
backup or the only checkout.

Copy mode (`input.workspace_copy`) needs no writable root: the worker duplicates the source into
its task temp directory (`GW_RUNNER_TMP_DIR`), mounts the copy writable, and writes
`changes.diff` and `changes.txt` into the task's `/out` artifacts. `.git` is excluded from the
diff. The copy is removed with the task directory; a crashed worker can leave one behind there.
Size the temp volume for the largest repository you allow.

## Budgets and alerts

Each application can set `budget_usd` and `budget_alert_pct`. Spend is the sum of
`requests.cost_usd` since the start of the current UTC month. At the budget, submissions are
rejected with `429 budget_exceeded`; at the alert percentage, the gateway sends one
`budget.alert` webhook per application per month. Set `budget_usd` to `0` to disable the cap; the
default alert threshold is `80`.

Subscription-backed tasks usually record no cost (`cost_usd` is null), so a budget does not cap
subscription usage; it bounds model-engine and API-key spend. API-equivalent costing for
subscription tokens is not implemented. Alert delivery needs a webhook configured on the
application; without one the alert is still recorded as sent for the month, so the details page
shows spend but no notification is delivered.

## Data retention

The worker prunes history at startup and hourly, in batches of 1000 rows, so a large backlog
never holds one long transaction.

| Variable | Default | Effect |
| --- | --- | --- |
| `GW_TASK_RETENTION` | `720h` (30 days) | Deletes `succeeded`, `failed`, `timed_out` and `cancelled` tasks finished before the cutoff. Their events go with them (cascade). Queued and running tasks are never touched. |
| `GW_REQUEST_RETENTION` | `2160h` (90 days) | Deletes usage rows older than the cutoff. |
| `GW_SESSION_RETENTION` | `168h` (7 days) | Deletes idle session volumes (unchanged). |
| `GW_FILE_RETENTION` | `168h` (7 days) | Deletes expired uploaded-file blobs (unchanged). |

Set either duration to `0` to disable that cleanup; an unparseable value keeps the default.
Pruning a task keeps its usage row: `requests.task_id` is set to `NULL` (migration 017), so
cost and token totals survive task retention.

Retention is a deployment policy, not a backup strategy. Take PostgreSQL and
`GW_FILES_DIR` backups before shortening a window; a short window cannot be undone.

## Deployment notes

- Only `gw-worker` needs the Docker socket. `gw` needs PostgreSQL, the admin token file and,
  for API accounts, `GW_MASTER_KEY_FILE`.
- The worker labels its containers with `gw.instance` (from the `gateway_instance` table) and
  only cleans up its own. Do not run two deployments against a cloned database without
  rotating that identifier.
- `gw` runs migrations itself (`migrate` is available separately for ordering).

## Spend reservations and admission

An application with a monthly budget has its remaining balance reserved before every paid operation: chat and embeddings through model engines, image generation, transcription and agent tasks. The reservation (`GW_BUDGET_RESERVE_USD`, default `0.05` per operation) is taken under a lock on the application row, so simultaneous requests at the boundary cannot each spend the same balance. When spent plus held plus the new hold would exceed the budget the request gets `429 budget_exceeded` before any provider is called.

A hold ends when the request finishes (direct operations), when its task leaves `queued`/`running`, or when it expires (15 minutes for direct operations, 2 hours for tasks), so a crash or restart never blocks an application permanently. After that the real cost is counted from the request records. Work whose price is unknown is therefore charged the reserve rather than treated as free, and an exhausted application never affects another one. Per-key request limits (`429 key_rate_limited`), per-application in-flight limits and the budget error are distinct error types. Applications without a budget are not tracked.

Not implemented: interactive and batch priority classes with starvation protection beyond the existing task priority, token and media-duration limits, and `Retry-After` hints for budget refusals (the budget resets monthly).

## Profile revisions, dry runs and rollback

Every profile create, update and rollback appends an immutable row to `profile_revisions` (a database trigger rejects updates) with the full snapshot (settings and targets), the actor, a summary and the time. `GET /admin/v1/profiles/{id}/revisions[/{rev}]` reads them; history survives deletion of the profile.

`POST /admin/v1/profiles/{id}/compare` with `{from, to, scenarios:[{name, mode, required_capabilities}]}` is a dry run: it lists changed fields and, per synthetic scenario, which target each revision would route to under the profile routing mode and engine capability matrix. It calls no provider and uses no user payload, so it is reproducible and free.

`POST /admin/v1/profiles/{id}/rollback` with `{revision, summary}` restores that snapshot as a new revision, audited as `profile.rollback`. New requests route by the restored profile immediately and deterministically; requests already executing keep the target they were routed to.

Not implemented for #39 (so the issue stays open): canary assignment and percentage rollout, pinning an in-flight operation or queued task to the revision it started under, latency/cost/schema-quality comparison from replayed fixtures, and a console view.
