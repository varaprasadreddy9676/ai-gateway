# 1. Observability

Status: proposed. Priority: first delivery.

## Goal

An operator can answer, without SQL or log spelunking:

- Is the gateway healthy? Are workers alive? Is the queue backing up?
- Which app/profile/engine is slow or failing?
- Are accounts healthy and saturated?
- What happened to one task/request, and where was the time spent?

The public `/v1` API is unchanged. All new data is computed from the existing gateway database, task
events and HTTP requests; no application code changes.

## Backend

### 1. Prometheus endpoint

Add `GET /metrics` on a separate listener so it is not exposed with the public API.

| Env | Default | Meaning |
| --- | --- | --- |
| `GW_METRICS_LISTEN` | `127.0.0.1:9090` | Separate listener. Empty disables metrics. |
| `GW_METRICS_PATH` | `/metrics` | Scrape path. |
| `GW_METRICS_NAMESPACE` | `gw` | Metric name prefix. |

Rules:

- Never serve `/metrics` on the public `:8080` listener.
- No request bodies, prompts, workspace paths, task IDs or credentials in labels.
- Label cardinality is bounded by apps/profiles/engines/accounts/routes; unknown routes collapse to
  `route="unknown"`.
- Use `github.com/prometheus/client_golang` and include the standard Go/process collectors.

#### Metric names

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `gw_http_requests_total` | counter | `route,method,status` | Admin/public HTTP requests. |
| `gw_http_request_duration_seconds` | histogram | `route,method` | HTTP latency. Default buckets. |
| `gw_tasks_total` | counter | `app,profile,engine,status` | Terminal task outcomes. |
| `gw_task_duration_seconds` | histogram | `app,profile,engine,status` | Task wall time. |
| `gw_task_queue_depth` | gauge | `queue` | Queued tasks (`status='queued'`). |
| `gw_tasks_inflight` | gauge | `app,profile` | Tasks currently `running`. |
| `gw_queue_oldest_seconds` | gauge | `queue` | Age of the oldest queued task. |
| `gw_account_health` | gauge | `engine,account` | 1 healthy/up, 0 otherwise. Account ID, not name. |
| `gw_account_concurrency_inuse` | gauge | `engine,account` | Running tasks on the account. |
| `gw_account_cooldown_seconds` | gauge | `engine,account` | Remaining cooldown, 0 when none. |
| `gw_provider_errors_total` | counter | `engine,error_type` | Auth/rate-limit/timeout/provider errors. |
| `gw_tokens_total` | counter | `app,profile,engine,direction` | `direction=input|output`; only reported values. |
| `gw_cost_usd_total` | counter | `app,profile,engine` | Recorded cost; see usage spec. |
| `gw_webhook_deliveries_total` | counter | `event,status` | `status=ok|retry|dead`. |
| `gw_budget_utilization_ratio` | gauge | `app` | Spend/budget, 0 when no budget. |
| `gw_worker_heartbeat_age_seconds` | gauge | `worker,role` | Age of last heartbeat. |
| `gw_worker_leader` | gauge | `role` | 1 for the current leader. |

Implementation notes:

- Counters increment at the same points that write `requests`/`tasks`/`webhook_deliveries` rows, so
  metrics and billed history cannot diverge materially.
- Gauges refresh on scrape from SQL with a short timeout (e.g. 2s); a failed query exports
  `gw_scrape_error 1` rather than stale success.
- If a label would exceed a hard cap (e.g. app count > 500), use `other` and log a warning.

### 2. Tracing

Use OpenTelemetry Go SDK with OTLP/HTTP export.

| Env | Default | Meaning |
| --- | --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | empty | Empty disables export. |
| `OTEL_SERVICE_NAME` | `ai-gateway` | Resource service name. |
| `OTEL_TRACES_SAMPLER_ARG` | `0.1` | Parent-based ratio sampler. |
| `OTEL_RESOURCE_ATTRIBUTES` | empty | Standard resource attributes. |

Spans:

```text
http.server request
  app.auth
  admission
  task.submit
  db.query (selected hot paths)
  river.insert
task.execute (worker)
  task.claim
  runner.create
  runner.wait
  provider.event (tool/usage only; no prompt text)
  task.finish
```

Attributes: `app.id`, `profile`, `engine`, `account.id`, `task.id`, `status`, `attempt`. Never include
prompts, tool output, workspace paths or keys. Propagate `traceparent`; add `trace_id`/`span_id` to
structured logs and include the existing `X-Request-ID` in spans and logs.

### 3. Admin observability API

These endpoints power the console and are independent of Prometheus:

#### `GET /admin/v1/observability/summary?window=1h`

`window` ∈ `15m`, `1h`, `6h`, `24h`, `7d` (default `1h`).

```json
{
  "window": "1h",
  "generated_at": "2026-12-11T10:00:00Z",
  "requests": { "total": 1200, "errors": 13, "error_rate": 0.0108, "p50_ms": 42, "p95_ms": 910 },
  "tasks": { "queued": 2, "running": 4, "succeeded": 90, "failed": 3, "cancelled": 1 },
  "queue": { "oldest_seconds": 12, "p95_wait_ms": 800 },
  "workers": { "online": 3, "stale": 1 },
  "accounts": { "up": 5, "down": 1, "cooldown": 1 }
}
```

#### `GET /admin/v1/observability/series?metric=tasks&window=24h&step=300`

Allowed `metric`: `requests`, `errors`, `tasks`, `latency`, `queue_depth`, `tokens`, `cost`.
`step` is seconds (min 60, max 86400) and must be aligned to the window.

```json
{
  "metric": "tasks",
  "window": "24h",
  "step": 300,
  "points": [
    { "at": "2026-12-11T09:00:00Z", "succeeded": 12, "failed": 1, "cancelled": 0, "queued": 3 }
  ]
}
```

#### `GET /admin/v1/observability/breakdown?window=24h&group_by=app`

`group_by` ∈ `app`, `profile`, `engine`, `account`.

```json
{
  "group_by": "engine",
  "items": [
    { "key": "codex", "label": "Codex", "tasks": 120, "failures": 4, "p95_ms": 42000,
      "input_tokens": 0, "output_tokens": 0, "cost_usd": 0, "inflight": 2 }
  ]
}
```

Query rules:

- All aggregates are computed from `tasks`, `requests`, `task_events`, `accounts`, `services_heartbeat`.
- Use the existing indexes; add `(created_at, status)` and `(finished_at, status)` indexes if needed.
- Bound the scanned range; `7d` may use hourly rollups later, but the first version may query raw rows.
- Return `503 observability_unavailable` with a safe message if the database query exceeds its timeout.

### 4. Logs

Keep structured logs. Add `trace_id` and `span_id`; retain `request_id`, `task_id`, `app_id`,
`profile`, `engine`, `account_id`. Never log keys, tokens, prompts or provider bodies. Add a panel
filter in the console for `task_id`/`request_id`.

## Frontend

### Navigation

Add a System tab:

```text
System: Services | Sessions | Logs | Observability | Audit | Settings | Setup
```

`/system?tab=observability`; deep-linkable. Admin-only (the whole console is admin-only today).

### Screen

Top bar: title **Observability**, window segmented control (`15m`, `1h`, `6h`, `24h`, `7d`),
auto-refresh toggle (15s), refresh button, "last updated" timestamp.

```text
┌ Observability ───────────────────────────── [1h] [24h] [7d]  Auto 15s  Refresh ┐
│ Requests  12.4k   Error 1.1%   P95 910ms   Queue 2 (oldest 12s)  Workers 3/4 │
├─────────────────────────────────────────────────────────────────────────────┤
│ [Throughput area chart]        [Latency p50/p95 line chart]                  │
│ [Task outcomes stacked bars]   [Queue depth + oldest-age line]               │
├─────────────────────────────────────────────────────────────────────────────┤
│ Breakdown: [Apps] [Profiles] [Engines] [Accounts]        table with sort      │
└─────────────────────────────────────────────────────────────────────────────┘
```

Components:

- `ObservabilityPanel` under `web/src/pages/system/`.
- Reuse the existing Recharts components/styles from Activity.
- Cards: total requests, error rate, p95 latency, queue depth/oldest, workers online/total,
  accounts up/cooldown.
- Charts: request throughput + errors; task outcomes; latency p50/p95; queue depth.
- Breakdown table: key, label, tasks, failures, p95, inflight, tokens, cost. Sortable; click a row
  to filter charts (client-side or via query param).
- Loading: skeleton cards/charts. Empty: "No requests in this window." Error: inline retry panel with
  request ID; do not clear the last good data silently.
- Respect `prefers-reduced-motion`; charts must have accessible text summaries/tables.

### Data fetching

- Use the existing TanStack Query setup; query keys `['observability', 'summary', window]`,
  `['observability','series',metric,window,step]`, `['observability','breakdown',group,window]`.
- `staleTime` 10s; background refetch only when auto-refresh is on.
- Abort in-flight requests on window change.
- Show a subtle "stale" badge if the last refresh failed.

## Tests

Backend:

- Metrics listener disabled by default in tests; enabling exposes `/metrics` and not on `:8080`.
- Counter/gauge values after a seeded task lifecycle; label cardinality guard.
- Summary/series/breakdown with empty, one-row, window-boundary and DB-timeout cases.
- Span attributes exclude prompts/keys; `traceparent` propagation.
- OpenAPI and docs updated.

Frontend:

- Window switch fetches the correct query and aborts the old request.
- Auto-refresh stops when toggled off/unmounted.
- Empty/loading/error states; reduced motion; keyboard navigation of tabs.
- Snapshot/visual check at desktop and mobile widths.

## Rollout

1. Metrics listener + collectors (no API change).
2. Admin summary/series/breakdown.
3. Console Observability tab.
4. Tracing behind env, off by default.

## Non-goals

- Per-task labels in Prometheus.
- A full APM replacement.
- Storing prompts in traces.
