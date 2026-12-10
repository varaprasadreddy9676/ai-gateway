# ai-gateway API Reference

The gateway exposes two HTTP API surfaces (default listen address `:8080`), plus an embedded admin web console at `/console/` (with `GET /console` redirecting `307` to `/console/`):

- **Public API (`/v1/*`)**: used by consuming applications with an application API key (`gwk_...`).
- **Admin API (`/admin/v1/*`)**: used by operators to manage accounts, logins, applications, keys, profiles, usage, and request logs with the admin token.

Machine-readable OpenAPI 3.1 specification for all implemented endpoints: [`api/openapi.yaml`](../api/openapi.yaml).

---

## Authentication

### Application keys (`/v1/*`)

Pass an application key in the `Authorization` header:

```http
Authorization: Bearer YOUR_APP_KEY
```

Keys are issued per application via `POST /admin/v1/applications/{id}/keys` and start with `gwk_` (followed by 64 hex characters; minimum accepted length is 12 characters). Requests are rejected with `401 unauthorized` if:

- The `Authorization: Bearer ` header is missing (`"application key required"`).
- The key does not start with `gwk_`, is shorter than 12 characters, does not match an active key, has been revoked, or belongs to a disabled application (`"invalid application key"`).

Every `/v1/*` request only ever routes to accounts in that application's allowlist (`PUT /admin/v1/applications/{id}/accounts`).

### Admin token (`/admin/v1/*`)

Pass the contents of `GW_ADMIN_TOKEN_FILE` (for example `deploy/compose/secrets/admin-token`) as a Bearer token:

```http
Authorization: Bearer YOUR_ADMIN_TOKEN
```

Missing or invalid tokens return `401 unauthorized` with `"admin token required"`.

---

## Request Rules & Error Envelope

- **Request ID:** Every response includes an `X-Request-ID` header (32 hex characters).
- **Body size limit:** JSON request bodies are capped at **2 MiB** (`2,097,152` bytes).
- **Strict JSON decoding:** All JSON bodies are decoded with `DisallowUnknownFields()`. Unrecognized fields or malformed JSON return `400 invalid_request` (`"invalid JSON request"` with `details` containing the decoder error string).
- **Router fallbacks:** Unknown paths return `404 not_found` (`"route not found"`). Disallowed HTTP methods return `405 method_not_allowed` (`"method not allowed"`).

### Standard error envelope

All JSON error responses share this shape:

```json
{
  "error": {
    "type": "invalid_request",
    "message": "invalid JSON request",
    "request_id": "0123456789abcdef0123456789abcdef",
    "details": null
  }
}
```

| Field | Type | Description |
|---|---|---|
| `error.type` | `string` | Machine-readable error identifier (e.g. `unauthorized`, `not_found`, `invalid_profile`, `no_eligible_account`). |
| `error.message` | `string` | Human-readable error summary. |
| `error.request_id` | `string` | Matches the response `X-Request-ID` header. |
| `error.details` | `any \| null` | Optional string or object with extra context, or `null`. |

---

## Public API (`/v1/*`)

### `POST /v1/chat/completions`

OpenAI-compatible chat completions endpoint backed by the gateway's task queue. The `model` field selects a **gateway profile name** (for example `chat-fast`).

**Request body:**

| Field | Type | Required | Notes |
|---|---|---|---|
| `model` | `string` | Yes | Configured profile name (non-whitespace). |
| `messages` | `array` | Yes | Non-empty list of `{ "role": "system" \| "user" \| "assistant", "content": "..." }`. |
| `stream` | `boolean` | No | Default `false`. When `true`, streams `text/event-stream` SSE chunks. |

> **Note:** Strict JSON decoding rejects unknown fields. Additional OpenAI parameters (such as `temperature`, `max_tokens`, or `tools`) are not currently accepted and will return `400 invalid_request`.

**Non-streaming response (`200 OK`, `application/json`):**

Waits up to 10 minutes for task completion.

```json
{
  "id": "chatcmpl-0123456789abcdef01234567",
  "object": "chat.completion",
  "created": 1700000000,
  "model": "chat-fast",
  "choices": [
    {
      "index": 0,
      "message": {
        "role": "assistant",
        "content": "Hello from the gateway."
      },
      "finish_reason": "stop"
    }
  ],
  "usage": {
    "prompt_tokens": 12,
    "completion_tokens": 6,
    "total_tokens": 18
  }
}
```

`usage` is omitted when the underlying engine does not report token counts (`input_tokens` and `output_tokens` both `0` or absent).

**Streaming response (`stream: true`, `200 OK`, `text/event-stream`):**

Emits SSE `data: <JSON>\n\n` frames with `object: "chat.completion.chunk"`:

1. Content delta chunks (`choices: [{ "index": 0, "delta": { "content": "..." }, "finish_reason": null }]`).
2. Optional usage chunk when reported (`choices: []`, `usage: { ... }`).
3. Final stop chunk (`choices: [{ "index": 0, "delta": {}, "finish_reason": "stop" }]`).
4. Stream terminator `data: [DONE]\n\n`.

If execution fails after `200 OK` streaming headers have already been sent, the server flushes a JSON error envelope (`{"error":{...}}`) onto the stream and closes it.

**Error statuses (before streaming starts):**

- `400 invalid_request`: missing `model`/`messages`, invalid message role, or unknown JSON field.
- `401 unauthorized`: missing or invalid application key.
- `502 task_failed` (or task error type): execution failed or timed out (`timeout`).
- `503 no_eligible_account`: no allowed account is enabled, healthy, off cooldown, and below `max_concurrency` (`details: {"reason": "no_eligible_account"}`).
- `503 task_unavailable`: task execution backend is unavailable.

---

### `GET /v1/models`

Lists profile names usable by the authenticated application (profiles that have at least one target matching an account allowed for this application).

**Response (`200 OK`):**

```json
{
  "object": "list",
  "data": [
    {
      "id": "chat-fast",
      "object": "model",
      "owned_by": "ai-gateway"
    }
  ]
}
```

---

### `POST /v1/tasks`

Submits an asynchronous or long-polled execution task against a named profile.

**Query parameters:**

- `wait` (`integer`, optional, `0`–`120`, default `0`): seconds to long-poll for a terminal status (`succeeded`, `failed`, `timed_out`, `cancelled`, `canceled`). Values outside `0..120` return `400 invalid_wait`.

**Headers:**

- `Idempotency-Key` (`string`, optional): scoped to `(application_id, idempotency_key)`. Reusing the same key with the identical request body returns the existing task (`200 OK`, or `202 Accepted` if `?wait=` expires while non-terminal). Reusing the key with a different body returns `409 idempotency_conflict`.

**Request body:**

| Field | Type | Required | Notes |
|---|---|---|---|
| `profile` | `string` | Yes | Must match an existing profile name (`400 invalid_profile` if unknown). |
| `input.instructions` | `string` | Yes | Non-whitespace task prompt (`400 invalid_task` if empty). |
| `input.files` | `array` | No | Inline files `{ "name": "path/file.txt", "text": "..." }` mounted read-only under `/workspace`. Total `text` size across all files must not exceed 1 MiB (`413 files_too_large`). `name` must be non-empty (`400 invalid_task`). |
| `output_schema` | `any JSON` | No | Written to `/workspace/.gw-output-schema.json` for structured engine output. |
| `session_id` | `string` | No | Stored on the task record (multi-turn session resumption is planned; see [Planned Features](#planned-features-not-yet-implemented)). |

**Responses:**

- `202 Accepted`: task queued/running when `wait` is `0`/omitted, or did not finish before `wait` elapsed.
- `200 OK`: task reached a terminal state within `wait`, or matched an existing `Idempotency-Key`.

```json
{
  "id": "8e1c2b3a4d5e6f708192a3b4c5d6e7f8",
  "profile": "chat-fast",
  "status": "succeeded",
  "input": {
    "instructions": "Summarize the attached file.",
    "files": [
      {
        "name": "notes.txt",
        "text": "Hello world"
      }
    ]
  },
  "created_at": "2026-01-01T12:00:00Z",
  "result": {
    "text": "Summary...",
    "structured": null,
    "input_tokens": 42,
    "output_tokens": 15,
    "files": [
      {
        "name": "report.md",
        "size": 128
      }
    ]
  }
}
```

- `result` is present when the task succeeded (`result.structured`, `result.input_tokens`, `result.output_tokens`, and `result.files` are omitted when empty/zero). `result.files` lists artifact files written under `/out` inside the runner container.
- `error` (`{ "message": "..." }`) is present when the task failed, timed out, or was cancelled by the worker.

**Errors:** `400 invalid_request` / `400 invalid_task` / `400 invalid_wait` / `400 invalid_profile`, `401 unauthorized`, `409 idempotency_conflict`, `413 files_too_large`, `500 queue_error` / `500 internal`, `503 queue_unavailable`.

---

### `GET /v1/tasks/{id}`

Returns the current state and output of a task owned by the calling application.

- `200 OK`: Task object (same schema as `POST /v1/tasks`).
- `404 not_found`: Task does not exist or belongs to a different application.

---

### `GET /v1/tasks/{id}/events`

Streams `text/event-stream` Server-Sent Events for a task owned by the calling application.

**Headers:**

- `Last-Event-ID` (`string`, optional): integer event ID; only events with `id > Last-Event-ID` are sent.

**Event format:**

```text
id: 1
event: queued
data: {}

id: 2
event: attempt_started
data: {"account_id":"...","engine":"codex","model":"gpt-5.4"}

id: 3
event: message
data: "Hello"

id: 4
event: result
data: {"text":"Hello","input_tokens":10,"output_tokens":5}
```

Observed event types (`event:`): `queued`, `attempt_started`, `message`, `usage`, `attempt_failed`, `result`, `failed`, `timed_out`, `cancelled`. The stream stays open until the client closes the connection.

**Errors:** `404 not_found` (if task does not exist or belongs to another application), `500 stream_unsupported`.

---

### `DELETE /v1/tasks/{id}`

Cancels a task owned by the calling application if its status is `queued` or `running`.

- `200 OK`: Updated task object (`status: "cancelled"`).
- `404 not_found`: `"active task not found"` (missing, owned by another application, or already in a terminal state).

---

## Admin API (`/admin/v1/*`)

### Accounts

| Method | Path | Description | Success Status |
|---|---|---|---|
| `GET` | `/admin/v1/accounts` | List all accounts ordered by `created_at` | `200 OK` |
| `POST` | `/admin/v1/accounts` | Create an account | `201 Created` |
| `PUT` | `/admin/v1/accounts/{id}` | Replace/update an account | `200 OK` |
| `DELETE` | `/admin/v1/accounts/{id}` | Delete an account (returns `409 account_in_use` if referenced) | `204 No Content` |
| `POST` | `/admin/v1/accounts/{id}/login` | Start interactive subscription login (`codex`, `claude_code`) | `202 Accepted` |
| `POST` | `/admin/v1/accounts/{id}/test` | Run credential/CLI health check and update `health` | `200 OK` |
| `POST` | `/admin/v1/accounts/{id}/credentials` | Store encrypted `api_key` for an `api_key` account | `200 OK` |
| `DELETE` | `/admin/v1/accounts/{id}/credentials` | Clear `api_key` or run CLI logout for `subscription` accounts | `204 No Content` |

**Account create/update request (`POST /admin/v1/accounts`, `PUT /admin/v1/accounts/{id}`):**

```json
{
  "name": "local-codex",
  "engine": "codex",
  "auth_method": "subscription",
  "config": {},
  "enabled": true,
  "max_concurrency": 1,
  "group_name": "default"
}
```

- `name`: required non-empty string.
- `engine`: `"codex"`, `"claude_code"`, or `"agy"`.
- `auth_method`: `"subscription"` or `"api_key"`.
- `enabled`: optional boolean, defaults to `true`.
- `max_concurrency`: optional integer; `0` or omitted defaults to `1`; values `< 0` return `400 invalid_account`.
- `config`: optional JSON object (worker recognizes `memory_bytes`, `nano_cpus`, and `fakecli_auth_failure`).
- `group_name`: optional string.

**Account response object:**

```json
{
  "id": "a1b2c3d4...",
  "name": "local-codex",
  "engine": "codex",
  "auth_method": "subscription",
  "state_volume": "gw-acct-a1b2c3d4...",
  "health": "unknown",
  "config": {},
  "enabled": true,
  "max_concurrency": 1,
  "health_detail": null,
  "login_expires_at": null,
  "group_name": "default",
  "cooldown_until": null,
  "created_at": "2026-01-01T12:00:00Z"
}
```

(`created_at` is `null` in `POST`/`PUT` responses and populated in `GET /admin/v1/accounts`.)

**Credentials & health check payloads:**

- `POST /admin/v1/accounts/{id}/credentials`: body `{ "api_key": "..." }` -> `200 OK` `{ "status": "configured" }`. Returns `400 invalid_credentials` if `api_key` is blank or account does not use `auth_method: "api_key"`.
- `POST /admin/v1/accounts/{id}/test`: no body -> `200 OK` `{ "status": "checked" }`, or `409 health_check_failed`.
- `DELETE /admin/v1/accounts/{id}/credentials`: no body -> `204 No Content`, or `409 logout_failed`.

---

### Login Sessions

Interactive subscription login runs the engine CLI inside a Docker container attached to the account's `state_volume`. Currently supported for `auth_method: "subscription"` on `codex` (`codex login --device-auth`) and `claude_code` (`claude auth login`).

| Method | Path | Description | Success Status |
|---|---|---|---|
| `POST` | `/admin/v1/accounts/{id}/login` | Start login session | `202 Accepted` (`{"session": {...}}`) |
| `GET` | `/admin/v1/logins/{sid}` | Poll login session status/challenge | `200 OK` |
| `POST` | `/admin/v1/logins/{sid}/input` | Send a single line (`{"text": "..."}`) to stdin | `204 No Content` |
| `DELETE` | `/admin/v1/logins/{sid}` | Cancel login session and remove container | `204 No Content` |

**Login session object:**

```json
{
  "id": "f1e2d3c4...",
  "account_id": "a1b2c3d4...",
  "status": "waiting_for_user",
  "verification_url": "https://example.com/device",
  "user_code": "ABCD-1234",
  "output": "...",
  "created_at": "2026-01-01T12:00:00Z",
  "finished_at": null
}
```

- `status`: `"pending"`, `"waiting_for_user"`, `"succeeded"`, `"failed"`, `"expired"`, or `"cancelled"`.
- `POST /admin/v1/logins/{sid}/input`: body `{ "text": "..." }` must be a single line without `\r` or `\n` (`409 login_input_failed` otherwise).

---

### Applications, Keys & Allowed Accounts

| Method | Path | Description | Success Status |
|---|---|---|---|
| `GET` | `/admin/v1/applications` | List applications ordered by `name` | `200 OK` |
| `POST` | `/admin/v1/applications` | Create application | `201 Created` |
| `PUT` | `/admin/v1/applications/{id}` | Update application | `200 OK` |
| `DELETE` | `/admin/v1/applications/{id}` | Delete application (`409 application_in_use` if referenced) | `204 No Content` |
| `POST` | `/admin/v1/applications/{id}/keys` | Issue an API key (no request body required) | `201 Created` |
| `GET` | `/admin/v1/applications/{id}/keys` | List active (non-revoked) key `id` and `prefix` | `200 OK` |
| `DELETE` | `/admin/v1/keys/{id}` | Revoke a key | `204 No Content` |
| `GET` | `/admin/v1/applications/{id}/accounts` | List allowed account IDs (`{"account_ids": [...]}`) | `200 OK` |
| `PUT` | `/admin/v1/applications/{id}/accounts` | Replace allowed account IDs (body: `["acct1", ...]`) | `200 OK` |

**Application request (`POST`/`PUT`):**

```json
{
  "name": "my-service",
  "group_name": "backend",
  "disabled": false
}
```

**Created key response (`POST /admin/v1/applications/{id}/keys`):**

```json
{
  "id": "k1...",
  "key": "gwk_...",
  "prefix": "gwk_12345678"
}
```

The plaintext `key` is returned once at creation and cannot be retrieved later.

---

### Profiles

Profiles map a client-facing name (such as `chat-fast` or `code-review`) to an ordered list of routing targets.

| Method | Path | Description | Success Status |
|---|---|---|---|
| `GET` | `/admin/v1/profiles` | List profiles and their targets | `200 OK` |
| `POST` | `/admin/v1/profiles` | Create a profile | `201 Created` |
| `PUT` | `/admin/v1/profiles/{id}` | Replace a profile and its targets | `200 OK` |
| `DELETE` | `/admin/v1/profiles/{id}` | Delete a profile | `204 No Content` |

**Profile request (`POST`/`PUT`):**

```json
{
  "name": "chat-fast",
  "kind": "agent",
  "capability": "chat",
  "defaults": {},
  "timeout_s": 600,
  "targets": [
    {
      "engine": "codex",
      "model": "gpt-5.4"
    },
    {
      "engine": "claude_code",
      "model": "claude-sonnet-4-6",
      "account_id": "optional-specific-account-id"
    }
  ]
}
```

- `name`: required unique string.
- `kind`: `"agent"` or `"model"`.
- `capability`: optional string, max 80 chars, lowercase alphanumeric plus `-` and `_` (`^[a-z0-9_-]+$`).
- `defaults`: optional JSON object (default `{}`).
- `timeout_s`: optional integer; `0` or omitted defaults to `600`; `< 0` returns `400 invalid_profile`.
- `targets`: required non-empty array of `{ "engine": "codex" | "claude_code" | "agy", "model": "...", "account_id": "..." }`.

**Routing order:** For a given application and profile, targets are evaluated in order (`position` `0, 1, ...`). Within a target, only accounts in the application's allowlist (`application_accounts`) that are enabled, not `health == "down"`, not in cooldown, and below `max_concurrency` are eligible, ordered least-busy first. On authentication/login failures, the worker records an exponential cooldown (60s, 120s, 240s, capped at 5m) and falls back to the next eligible account.

---

### Usage & Request Logs

#### `GET /admin/v1/usage`

Returns aggregated request counts, failures, token totals, and duration in milliseconds.

**Query filters (all optional):** `application`, `account`, `engine`, `from` (inclusive `timestamptz`), `to` (exclusive `timestamptz`).

**Response (`200 OK`):**

```json
{
  "requests": 42,
  "failures": 2,
  "input_tokens": 12000,
  "output_tokens": 3400,
  "duration_ms": 84500
}
```

#### `GET /admin/v1/requests`

Lists individual request log entries ordered newest first (`started_at DESC, id DESC`).

**Query parameters:**

- Same filters as `/admin/v1/usage` (`application`, `account`, `engine`, `from`, `to`).
- `limit` (`integer`, `1`–`1000`, default `100`).
- `offset` (`integer`, `>= 0`, default `0`).

**Response (`200 OK`):**

```json
{
  "data": [
    {
      "id": 1,
      "application_id": "app-id",
      "profile": "chat-fast",
      "kind": "task",
      "engine": "codex",
      "account_id": "acct-id",
      "model": "gpt-5.4",
      "task_id": "task-id",
      "started_at": "2026-01-01T12:00:00Z",
      "duration_ms": 1250,
      "status": "succeeded",
      "input_tokens": 100,
      "output_tokens": 50
    }
  ],
  "limit": 100,
  "offset": 0
}
```

---

## Planned Features (Not Yet Implemented)

Per [`docs/PLAN.md`](PLAN.md), the following capabilities are planned for upcoming increments and are **not** included in [`api/openapi.yaml`](../api/openapi.yaml):

- **Planned (Increment 2) — Multi-turn sessions:** `POST /v1/tasks` accepts and stores `session_id`, and the database schema/engine adapters contain session scaffolding, but end-to-end session continuation and session management endpoints are not yet wired into task execution.
- **Planned (Increment 2) — Headless `agy` login flow:** `POST /admin/v1/accounts/{id}/login` currently supports `codex` and `claude_code` subscription accounts only; headless Google sign-in for `agy` is planned.
- **Planned (Increment 3) — Model engines via Bifrost & additional OpenAI-compatible endpoints:** `openai`, `anthropic`, `gemini`, `ollama`, and `openai_compatible` engines (allowing mixed model and agent targets in profiles), plus embeddings, image generation, and audio transcription endpoints, are planned.
- **Planned (Increment 4) — Files & artifacts endpoints:** `POST /v1/tasks` currently accepts inline `input.files` (up to 1 MiB) and reports artifact filenames/sizes in `result.files`; dedicated file upload and artifact download endpoints are planned.

---

## Admin activity and detail APIs (`/admin/v1/*`)

All endpoints below require the admin Bearer token described above. List responses use `data`, `limit`, and `offset`; defaults are `limit=100&offset=0`, with `limit` from 1 through 1000. Invalid filters and ranges return `400 invalid_filter`. Timestamps are RFC 3339. `from` is inclusive and `to` is exclusive. When a stored value is unavailable, the API returns `null` rather than inferring one.

### `GET /admin/v1/tasks`

Lists tasks newest first. Filters are applied in PostgreSQL before pagination:

- `status`, `application`, `account`, and `profile` are exact matches.
- `from` and `to` filter `created_at`.

```json
{
  "data": [
    {
      "id": "task-id",
      "application": "app-id",
      "profile": "assistant",
      "engine": "codex",
      "account": "account-id",
      "status": "succeeded",
      "attempt": 1,
      "created_at": "2026-12-10T10:00:00Z",
      "started_at": "2026-12-10T10:00:01Z",
      "finished_at": "2026-12-10T10:00:08Z",
      "duration_ms": 7000
    }
  ],
  "limit": 100,
  "offset": 0
}
```

`duration_ms` is elapsed time from start to finish, or the current elapsed time for a running task; it is `null` if the task has not started.

### `GET /admin/v1/tasks/{id}`

Returns task state with its event page, result summary, persisted artifact list, and recorded attempts chain. Accepts the standard `limit` and `offset` parameters for `events`.

```json
{
  "task": {
    "id": "task-id",
    "application": "app-id",
    "profile": "assistant",
    "engine": "codex",
    "account": "account-id",
    "status": "succeeded",
    "attempt": 1,
    "created_at": "2026-12-10T10:00:00Z",
    "started_at": "2026-12-10T10:00:01Z",
    "finished_at": "2026-12-10T10:00:08Z",
    "duration_ms": 7000
  },
  "events": [{"id":1,"type":"queued","data":{},"created_at":"2026-12-10T10:00:00Z"}],
  "events_limit": 100,
  "events_offset": 0,
  "result_summary": {"input_tokens":12,"output_tokens":8,"artifact_count":1,"text_bytes":42},
  "artifacts": [{"id":"file-id","name":"result.txt","size":42,"content_type":"text/plain","sha256":"...","created_at":"2026-12-10T10:00:08Z","expires_at":"2026-12-17T10:00:08Z"}],
  "attempts": [{"account_id":"account-id","engine":"codex","model":"model-name","status":"succeeded"}]
}
```

Credential-like fields in event objects and credential strings in event text are redacted. The task result summary reports counts and text length; artifact metadata does not expose file contents. Artifacts recorded in the task result are included even if file storage metadata has not been persisted; their `id`, content type, hash, and timestamps are `null`. Unknown task IDs return `404 not_found`.

### `POST /admin/v1/tasks/{id}/cancel`

Cancels a queued or running task, sets `finished_at`, appends a `cancelled` event, and returns `{"task": ...}`. An unknown ID returns `404 not_found`; a task that has already finished returns `409 task_not_active`.

### `GET /admin/v1/activity/series`

Aggregates persisted `requests` into time buckets. `bucket` is `hour` (default) or `day`. `from` and `to` default to the last seven days and now; ranges may not exceed 366 days. Empty buckets are included. Pagination applies to the bucket series.

```json
{
  "data": [{"bucket":"2026-12-10T10:00:00Z","requests":12,"failures":2,"input_tokens":400,"output_tokens":250}],
  "bucket":"hour",
  "from":"2026-12-10T00:00:00Z",
  "to":"2026-12-11T00:00:00Z",
  "limit":100,
  "offset":0
}
```

Failures are requests whose status is not `succeeded`; unknown token counts contribute zero to the bucket total.

### `GET /admin/v1/accounts/{id}/details`

Returns the account record, assigned applications, its latest 20 requests, active tasks, login expiry, last recorded account check time, and the worker-recorded version for that account's engine.

```json
{
  "account": {"id":"account-id","name":"Primary","engine":"codex","health":"healthy","enabled":true},
  "applications": [{"id":"app-id","name":"Console","disabled":false}],
  "recent_requests": [{"id":17,"profile":"assistant","kind":"task","task_id":"task-id","started_at":"2026-12-10T10:00:01Z","duration_ms":7000,"status":"succeeded"}],
  "active_tasks": [],
  "login_expires_at": null,
  "last_health_check": null,
  "engine_version": "0.172.0"
}
```

`last_health_check` is `null` until an account check job has been recorded. `engine_version` is `null` until the worker records one.

### `GET /admin/v1/applications/{id}/details`

Returns the application, allowed accounts, key metadata, requests from the last seven days, and last activity time.

```json
{
  "application": {"id":"app-id","name":"Console","disabled":false},
  "allowed_accounts": [{"id":"account-id","name":"Primary","engine":"codex","enabled":true}],
  "keys": [{"id":"key-id","prefix":"gwk_abc12345","created_at":null,"last_used_at":"2026-12-10T10:00:00Z","revoked_at":null}],
  "request_volume_7d": {"requests":12,"failures":2,"input_tokens":400,"output_tokens":250,"duration_ms":90000},
  "last_activity":"2026-12-10T10:00:00Z"
}
```

The current database schema does not store key creation timestamps, so `created_at` is `null`; keys are never returned in full and revoked keys remain listed with `revoked_at` set.

### `GET /admin/v1/overview`

Summarizes request outcomes for the selected range (default: last seven days), current queued/running task counts, enabled connected accounts, and issues based on persisted state. Issue types are `login_expired`, `account_cooldown`, `worker_offline`, and `bifrost_unreachable`. Worker heartbeats older than 45 seconds count as offline. Bifrost status is checked only when Bifrost is configured. Pagination applies to the `issues` array.

```json
{
  "from":"2026-12-03T10:00:00Z",
  "to":"2026-12-10T10:00:00Z",
  "requests":100,
  "failures":8,
  "success_rate":0.92,
  "active_tasks":3,
  "queued_tasks":4,
  "connected_accounts":2,
  "worker_last_heartbeat":"2026-12-10T10:00:00Z",
  "bifrost_status":null,
  "issues":[],
  "issues_total":0,
  "limit":100,
  "offset":0
}
```

`success_rate` is `null` when the selected range contains no requests. `bifrost_status` is `null` when Bifrost is not configured. Connected accounts are enabled accounts whose persisted health is `healthy` or `up`.
