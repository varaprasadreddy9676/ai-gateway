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

Request log fields: `method`, `path`, `status`, `duration_ms`, `request_id`. The same
`X-Request-ID` is returned to the client, so a report can be matched to a log line.

`/healthz` and `/readyz` are not logged, so probe traffic does not bury real requests. The
standard library logger is bridged into the structured logger; older call sites still emit one
structured line. Panics are logged with a stack and returned to the client as the standard
`500 internal` envelope, without the panic value.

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
