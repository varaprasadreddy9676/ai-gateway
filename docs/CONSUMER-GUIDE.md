# Application Consumer Guide

This guide explains how to integrate a client application with **ai-gateway** using its public `/v1/*` HTTP API. You do not need to know anything about gateway internals, routing databases, or container orchestration to use it.

All examples use synthetic values against a local gateway at `http://localhost:8080`.

---

## 1. Authentication and Request Conventions

### Application API Keys

Every `/v1/*` endpoint requires an application key issued by a gateway operator (`gwk_...`) in the `Authorization` header:

```sh
export GW_BASE_URL="http://localhost:8080"
export GW_APP_KEY="gwk_example_0000000000000000000000000000000000000000000000000000000000000000"
```

Pass it as a Bearer token:

```sh
curl -fsS "${GW_BASE_URL}/v1/models" \
  -H "Authorization: Bearer ${GW_APP_KEY}"
```

Authentication rules:
- Missing `Authorization: Bearer ...` returns `401 unauthorized` (`"application key required"`).
- Keys that do not start with `gwk_`, are shorter than 12 characters, are revoked, or belong to a disabled application return `401 unauthorized` (`"invalid application key"`).
- Keys are scoped to a single application. Resources you create (tasks, sessions, uploaded files, artifacts) are isolated to your application; accessing another application's resource returns `404 not_found`.

### Request IDs, Body Limits, and Health Probes

- **Correlation headers:** Every response includes `X-Request-ID` (32 hex characters). You may send `X-Client-Request-ID` (up to 255 characters; falls back to `X-Request-ID` if sent) on task submissions so operators can correlate your logs with gateway task records.
- **Strict JSON decoding:** JSON request bodies are capped at **2 MiB** and reject unknown fields with `400 invalid_request`.
- **Probes (unauthenticated):**
  - `GET /healthz` returns `200 OK` (`{"status":"ok"}`) when the HTTP process is up.
  - `GET /readyz` returns `200 OK` when PostgreSQL (and, if configured, the worker) is ready, or `503 Service Unavailable`.

### HTTP Error Envelope

HTTP-level rejections (validation, auth, rate limits, budgets, missing resources) return a standard JSON error envelope:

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

---

## 2. Discovering Profiles and Capabilities

Before submitting tasks or creating sessions, you can inspect what profiles your application may call and what features each profile supports right now.

### List Usable Profiles (`GET /v1/models`)

```sh
curl -fsS "${GW_BASE_URL}/v1/models" \
  -H "Authorization: Bearer ${GW_APP_KEY}"
```

Returns `{"object": "list", "data": [{"id": "<profile>", "object": "model", "owned_by": "ai-gateway", "capabilities": { ... }}]}`.

### Inspect Profile Capabilities (`GET /v1/profiles/{profile}/capabilities`)

```sh
curl -fsS "${GW_BASE_URL}/v1/profiles/code-review/capabilities" \
  -H "Authorization: Bearer ${GW_APP_KEY}"
```

Example response (`200 OK`, or `404 not_found` if the profile does not exist):

```json
{
  "profile": "code-review",
  "available": true,
  "timeout_seconds": 600,
  "targets": [
    {
      "engine": "codex",
      "model": "gpt-5-codex",
      "status": "available",
      "capabilities": {
        "structuredOutput": true,
        "tools": true,
        "vision": true,
        "sessions": true,
        "interactiveInput": true,
        "workspaceWrite": true,
        "reasoningEffort": true,
        "maxContextTokens": 200000,
        "maxOutputTokens": 32768,
        "speed": true
      }
    }
  ],
  "limits": {
    "inline_files_bytes": 1048576,
    "file_bytes": 26214400,
    "task_input_bytes": 209715200
  }
}
```

What to check in this response:
- `available`: `true` if at least one target currently has `status: "available"`.
- `timeout_seconds`: profile execution timeout in seconds.
- `targets[].status`: `"available"`, `"disabled"`, `"health_down"`, `"credentials_missing"`, `"cooldown"`, or `"at_capacity"`. When in `"cooldown"`, `cooldown_until` (RFC 3339 timestamp) is included if still in the future. Account IDs and names are operator details and are not exposed.
- `targets[].capabilities`: boolean flags (`structuredOutput`, `tools`, `vision`, `sessions`, `interactiveInput`, `workspaceWrite`, `reasoningEffort`, optional `speed`) and token limits (`maxContextTokens`, `maxOutputTokens`). If your request requires a capability (such as `structuredOutput`, `vision`, `sessions`, or `workspaceWrite`) that no target in the profile supports, task or session creation returns `422 incompatible_profile` with `error.details.required` and `error.details.missing_by_target`.
- `limits`: effective byte caps for `inline_files_bytes` (1 MiB), `file_bytes` (per uploaded file, default 25 MiB), and `task_input_bytes` (combined task input files, default 200 MiB).

---

## 3. Submitting a Task with `Idempotency-Key`

Tasks execute `input.instructions` asynchronously against a named `profile` via `POST /v1/tasks`.

- Always supply a unique `Idempotency-Key` header per logical task (for example, a UUID or `<job-id>-<step>`).
- Optional query parameter `?wait=<0..120>` (default `0`):
  - `?wait=0`: returns `202 Accepted` immediately with the queued `Task` object.
  - `?wait=N` (`1..120`): long-polls up to `N` seconds; returns `200 OK` if the task reaches a terminal state within `N` seconds, or `202 Accepted` if still `queued` or `running`. Values outside `0..120` return `400 invalid_wait`.

```sh
IDEM_KEY="review-job-42-turn-1"

curl -fsS -X POST "${GW_BASE_URL}/v1/tasks?wait=30" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: ${IDEM_KEY}" \
  -H "X-Client-Request-ID: app-trace-42" \
  -d '{
    "profile": "code-review",
    "input": {
      "instructions": "Summarize the release checklist in three bullet points."
    }
  }'
```

### Idempotency Guarantees

`Idempotency-Key` is scoped to `(application_id, idempotency_key)`:
- **Exact replay:** Sending the same `Idempotency-Key` with the exact same request payload returns the existing task (`200 OK` when `?wait=0` or when the task finishes within `?wait=N`; `202 Accepted` if `?wait=N` expires while still active).
- **Safe reconnect:** Idempotent replays bypass in-flight caps, budget caps, file expiry checks, and account availability checks (per-key minute rate limiting still applies).
- **Payload mismatch:** Reusing an `Idempotency-Key` with a different JSON payload returns `409 idempotency_conflict`.

### Task Lifecycle Statuses

| `status` | Terminal? | Meaning |
| --- | --- | --- |
| `queued` | No | Accepted and waiting for an eligible worker/account |
| `running` | No | Claimed by a worker and executing |
| `succeeded` | Yes | Completed; `result` contains output |
| `failed` | Yes | Failed; `error` contains the typed error object |
| `timed_out` | Yes | Exceeded profile timeout; `error` has `error_code: "timeout"` |
| `cancelled` / `canceled` | Yes | Cancelled; `error` has `error_code: "cancelled"` |

---

## 4. Attaching Input Files

You can attach files inline for small UTF-8 text snippets, or upload binary/larger files first and reference their IDs. Both are mounted read-only inside the task container (at `/workspace`, or at `/inputs` when a source workspace is mounted).

### Option A: Inline UTF-8 Files (`input.files`)

Each item has `{"name": "relative/path.txt", "text": "..."}`. Names must be relative and must not be `.`, `..`, absolute, or escape via `..`. Combined `text` size across all inline files in a single task must not exceed **1 MiB** (`413 files_too_large`).

```sh
curl -fsS -X POST "${GW_BASE_URL}/v1/tasks?wait=30" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: inline-files-1" \
  -d '{
    "profile": "code-review",
    "input": {
      "instructions": "Compare config.example.json and notes.txt.",
      "files": [
        {"name": "notes.txt", "text": "Target latency is under 200ms."},
        {"name": "docs/config.example.json", "text": "{\"timeoutMs\": 200}"}
      ]
    }
  }'
```

### Option B: Upload Files First (`POST /v1/files` + `input.file_ids`)

1. Upload one or more files using `multipart/form-data`:

```sh
curl -fsS -X POST "${GW_BASE_URL}/v1/files" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -F "files=@./sample-spec.md" \
  -F "files=@./diagram.png"
```

Response (`201 Created`):

```json
[
  {"id": "f1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6", "name": "sample-spec.md", "size": 1842},
  {"id": "0a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d", "name": "diagram.png", "size": 42190}
]
```

2. Reference those IDs in `input.file_ids`:

```sh
curl -fsS -X POST "${GW_BASE_URL}/v1/tasks?wait=30" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: uploaded-files-1" \
  -d '{
    "profile": "code-review",
    "input": {
      "instructions": "Review the attached spec and diagram.",
      "file_ids": [
        "f1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6",
        "0a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d"
      ]
    }
  }'
```

Important file rules:
- Filenames are sanitized to safe basenames; duplicate workspace names across `input.files` and `input.file_ids` return `400 duplicate_file_name`.
- Each `file_ids` entry must belong to your application, have `kind: "input"`, and not be expired (`400 invalid_file` otherwise). Default retention is 7 days.
- Image files (`.png`, `.jpg`, `.jpeg`, `.webp`, `.gif` or `image/*` content type) require a profile target with `vision: true` (`422 incompatible_profile` otherwise).
- Default size limits: `25 MiB` per uploaded file (`413 file_too_large`), `200 MiB` combined per task (`413 files_too_large`), `1 GiB` per-application upload quota (`413 quota_exceeded`).
- Inspect, download, or delete uploaded files with `GET /v1/files/{id}`, `GET /v1/files/{id}/content`, and `DELETE /v1/files/{id}` (`204 No Content`).

---

## 5. Read-Only Source Workspace with `source_revision`

When your application checks out a repository under the gateway's configured workspace root (and the gateway operator has enabled `allow_workspaces: true` on your application), you can run an agent in **isolated read-only mode** pinned to an exact Git commit.

Set:
- `input.workspace`: relative directory path under the configured workspace root (no `..` or absolute paths).
- `input.workspace_mode`: `"isolated_readonly"`.
- `input.source_revision`: the full 40-character SHA-1 or 64-character SHA-256 commit ID that `.git/HEAD` in the checkout must match.

> **Important:**
> - Always include `"workspace_mode": "isolated_readonly"` when passing `source_revision` (an older alias `workspace_revision` implies `isolated_readonly` when `workspace_mode` is omitted, and if both are sent they must match).
> - The checkout on disk must be at a **detached `HEAD`** (`.git/HEAD` must be a regular file containing the commit SHA). If `.git/HEAD` points to a branch ref or a different SHA, the task fails with `error_code: "workspace_error"`.
> - `isolated_readonly` cannot be combined with `session_id`, `workspace_write`, or `workspace_copy`, and is supported on `codex` and `claude_code` engines.
> - Inside the container, the checkout is mounted read-only at `/source`, `/workspace` is an empty temporary directory, `/scratch` is temporary scratch space, and repository configuration files (`.codex`, `.claude`, `.mcp.json`, `AGENTS.md`, `CLAUDE.md`) are never treated as gateway instructions. Attached `files`/`file_ids` appear under `/inputs`.

```sh
curl -fsS -X POST "${GW_BASE_URL}/v1/tasks" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: audit-rev-01234567" \
  -d '{
    "profile": "code-review",
    "input": {
      "instructions": "Inspect /source/src/auth.ts and list any missing null checks.",
      "workspace": "repos/demo-service",
      "workspace_mode": "isolated_readonly",
      "source_revision": "0123456789abcdef0123456789abcdef01234567"
    }
  }'
```

Other valid `workspace_mode` values (when allowed by application permissions): `"none"`, `"direct_write"` (cannot use `source_revision`), `"isolated_copy"`, and `"isolated_build"`.

---

## 6. Structured Output (`output_schema`)

To receive validated JSON in `task.result.structured`, pass a JSON Schema in `output_schema`:

- The gateway validates your schema before queueing (`400 invalid_schema` if invalid; external schema `$ref`s are disabled).
- Profiles must have at least one target with `structuredOutput: true` (`422 incompatible_profile` otherwise).
- **Codex isolated mode strictness:** When running `codex` with an isolated `workspace_mode` (`isolated_readonly`, `isolated_copy`, `isolated_build`), every object schema that defines `properties` must set `"additionalProperties": false` and list **every** property in `"required"`.

```sh
curl -fsS -X POST "${GW_BASE_URL}/v1/tasks?wait=60" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: structured-review-1" \
  -d '{
    "profile": "code-review",
    "input": {
      "instructions": "Audit /source/src/auth.ts and return findings.",
      "workspace": "repos/demo-service",
      "workspace_mode": "isolated_readonly",
      "source_revision": "0123456789abcdef0123456789abcdef01234567"
    },
    "output_schema": {
      "type": "object",
      "additionalProperties": false,
      "required": ["summary", "findings"],
      "properties": {
        "summary": {"type": "string"},
        "findings": {
          "type": "array",
          "items": {
            "type": "object",
            "additionalProperties": false,
            "required": ["file", "severity", "detail"],
            "properties": {
              "file": {"type": "string"},
              "severity": {"type": "string", "enum": ["low", "medium", "high"]},
              "detail": {"type": "string"}
            }
          }
        }
      }
    }
  }'
```

When the task succeeds, `result.structured` holds the parsed JSON matching `output_schema` and `result.text` holds the raw text output. If the model's output violates the schema, the gateway automatically performs one schema-correction retry (if profile timeout permits); if it still fails validation, the task finishes with `status: "failed"` and `error.error_code: "invalid_output"`.

---

## 7. Sessions and Follow-Up Turns

Sessions preserve multi-turn CLI agent conversations on the same pinned engine, account, and persistent agent state volume across turns. Sessions require a profile with at least one target where `sessions: true` (`422 incompatible_profile` otherwise).

### Step 1: Create a Session (`POST /v1/sessions`)

```sh
SESSION_ID=$(curl -fsS -X POST "${GW_BASE_URL}/v1/sessions" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -H "Content-Type: application/json" \
  -d '{"profile": "code-review"}' | jq -r '.id')
```

You may optionally pin a workspace at session creation (`workspace`, `workspace_write`, `workspace_copy`, subject to application permissions; `workspace_write` and `workspace_copy` are mutually exclusive). Note that isolated `workspace_mode` values cannot be used inside sessions.

### Step 2: Send Turn 1 and Follow-Up Turns

You can send turns either via `POST /v1/sessions/{id}/messages` (which omits `profile` and `session_id` from the body because both come from the URL/session) or via `POST /v1/tasks` with `"profile"` and `"session_id"`. Both support `?wait=0..120` and `Idempotency-Key`.

```sh
# Turn 1 via POST /v1/sessions/{id}/messages
curl -fsS -X POST "${GW_BASE_URL}/v1/sessions/${SESSION_ID}/messages?wait=60" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: session-turn-1" \
  -d '{
    "input": {
      "instructions": "Remember the project codename: harbor-7."
    }
  }'

# Turn 2 (follow-up)
curl -fsS -X POST "${GW_BASE_URL}/v1/sessions/${SESSION_ID}/messages?wait=60" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: session-turn-2" \
  -d '{
    "input": {
      "instructions": "What codename did I give you?"
    }
  }'
```

Key session semantics:
- **Pinning:** Turn 1 pins `engine`, `account_id`, and `agent_session_id` (and `workspace` if provided on turn 1). Later turns inherit the session's workspace when `input.workspace` is omitted; passing a different workspace returns `400 workspace_session_mismatch`.
- **Serialized turns:** Turns in the same session are assigned a monotonic sequence (`session_seq`) and execute sequentially.
- **No mid-session account failover:** Because conversation state belongs to one account, if that account becomes disabled, down, cooling down, or at capacity, submission returns `503 session_account_unavailable` (or the task fails with `error_code: "session_account_unavailable"`, `retryable: true`).
- **Continuity fallback:** If the underlying provider loses its native session state, the gateway automatically replays up to 32 KiB of prior succeeded turns as context and sets `result.session_continuity = "reconstructed"` (instead of `"native"`).

### Step 3: Inspect or Delete a Session

```sh
# Inspect session state, context_version, and up to the latest 100 turns
curl -fsS "${GW_BASE_URL}/v1/sessions/${SESSION_ID}" \
  -H "Authorization: Bearer ${GW_APP_KEY}"

# Delete an idle session (returns 202 {"status":"deleting"} or 204 No Content)
curl -fsS -X DELETE "${GW_BASE_URL}/v1/sessions/${SESSION_ID}" \
  -H "Authorization: Bearer ${GW_APP_KEY}"
```

`DELETE /v1/sessions/{id}` returns `404 not_found` if the session does not exist, belongs to another application, or still has `queued`/`running` tasks. Idle sessions expire automatically after `GW_SESSION_RETENTION` (default 7 days).

---

## 8. Polling Tasks and Streaming Events

### Poll an Existing Task (`GET /v1/tasks/{id}`)

```sh
curl -fsS "${GW_BASE_URL}/v1/tasks/${TASK_ID}" \
  -H "Authorization: Bearer ${GW_APP_KEY}"
```

Poll until `status` is one of `succeeded`, `failed`, `timed_out`, `cancelled`, or `canceled`.

### Stream Real-Time Events (`GET /v1/tasks/{id}/events`)

The SSE stream emits `id`, `event`, and JSON `data` lines and closes automatically once the task's terminal event (`result`, `failed`, `timed_out`, or `cancelled`) has been delivered:

```sh
curl -N "${GW_BASE_URL}/v1/tasks/${TASK_ID}/events" \
  -H "Authorization: Bearer ${GW_APP_KEY}"
```

Common event types: `queued`, `attempt_started`, `workspace_prepared`, `engine_version`, `delta`, `message`, `reasoning`, `tool_call`, `tool_result`, `question`, `input`, `usage`, `execution_retry`, `session_continuity`, `attempt_failed`, `requeued`, `result`, `failed`, `timed_out`, `cancelled`.

If the task uses an interactive custom CLI that emits a `question` event, reply with `POST /v1/tasks/{id}/input` (`{"text": "..."}`, 1–4000 characters; returns `202 Accepted` or `409 task_not_running` / `409 not_interactive`).

---

## 9. Recovering After Interruption

If your application crashes, loses its connection, or times out while waiting:

1. **Before you received a `task.id` (submission interrupted):**
   Retry `POST /v1/tasks` (or `POST /v1/sessions/{id}/messages`) with the **exact same `Idempotency-Key` and request body**. The gateway returns the already-created task (`200 OK` or `202 Accepted`) instead of queuing a duplicate.
2. **After you have `task.id`:**
   - Call `GET /v1/tasks/{id}` to read current status, `result`, or `error`.
   - Or resume the SSE stream with `Last-Event-ID: <lastNumericEventId>` (or `?cursor=<lastNumericEventId>`):
     ```sh
     curl -N "${GW_BASE_URL}/v1/tasks/${TASK_ID}/events" \
       -H "Authorization: Bearer ${GW_APP_KEY}" \
       -H "Last-Event-ID: 42"
     ```
3. **If the gateway worker restarted mid-task:**
   The gateway automatically detects stale worker heartbeats (30s) and requeues the task up to 3 total attempts (emitting a `requeued` event with `{"reason":"worker_lost"}`). If all 3 attempts lose their worker, the task fails with `{"type":"worker_lost","message":"The worker stopped while running this task, and no attempts are left."}`.
4. **In a multi-turn session:**
   Call `GET /v1/sessions/{id}` and inspect `context_version` and `turns` (each turn has `task_id`, `sequence`, `status`) to determine whether your last turn was accepted and whether it completed before sending the next turn.

---

## 10. Rate Limits, Budgets, and `retry_after_seconds`

Rate limiting can happen at **submission time** (HTTP `429`) or **during execution** (inside `task.error`). Handle both.

### HTTP `429` at Submission Time

| Scenario | `error.type` | `Retry-After` Header | `error.details` | Retryable? |
| --- | --- | --- | --- | --- |
| Per-key minute limit exceeded | `rate_limited` | Seconds until next UTC minute (`>= 1`) | `{"limit", "window": "minute", "retry_after_seconds"}` | Yes, after waiting |
| Application `max_inflight` reached | `rate_limited` | `5` (seconds) | `{"inflight", "limit"}` | Yes, after waiting |
| Monthly application budget spent | `budget_exceeded` | Not set | `{"budget_usd", "spent_usd", "budget_spend_micros", "budget_basis", "budget_included_estimated", "period"}` | No (until budget raised or next UTC month) |

### Execution-Time `retry_after_seconds` (`task.error`)

When a task fails with `error_code: "rate_limited"` or `error_code: "no_eligible_account"` (and accounts are cooling down), `task.error` includes:
- `retry_after_seconds`: integer seconds remaining on the shortest gateway account cooldown (gateway cooldowns escalate `60s`, `120s`, `240s`, capped at `300s`).
- `retry_after_source`: `"gateway_cooldown"`.

Wait at least `retry_after_seconds` (from the `Retry-After` header, `error.details.retry_after_seconds`, or `task.error.retry_after_seconds`) before submitting a new retry.

---

## 11. Cancelling a Task (`POST /v1/tasks/{id}/cancel`)

Use `POST /v1/tasks/{id}/cancel` for idempotent cancellation:

```sh
curl -fsS -X POST "${GW_BASE_URL}/v1/tasks/${TASK_ID}/cancel" \
  -H "Authorization: Bearer ${GW_APP_KEY}"
```

Behaviour:
- If the task is `queued` or `running`, it transitions atomically to `status: "cancelled"`, records a `cancelled` event (closing any open SSE stream), and returns `200 OK` with the `Task` object (`error.error_code: "cancelled"` once worker finalizes).
- If the task already finished (`succeeded`, `failed`, `timed_out`, or already `cancelled`), `POST /v1/tasks/{id}/cancel` **still returns `200 OK`** with the current `Task` unchanged, making it safe to retry after network failures.
- Returns `404 not_found` only if the task does not exist or belongs to another application.

(By contrast, `DELETE /v1/tasks/{id}` returns `404 not_found` if the task is no longer `queued` or `running`.)

---

## 12. Task Artifacts

Regular files written by the agent into `/out` during execution are captured as artifacts when the task succeeds (symlinks and special files are refused; default caps are 100 files and 100 MiB total, 25 MiB per file). In `workspace_copy` mode, `changes.txt` and `changes.diff` are also written to `/out`.

A succeeded task lists `{name, size}` entries in `task.result.files` (and `task.result.files_truncated: true` if capped). To get downloadable file IDs:

```sh
# 1. List artifact metadata (returns FileMetadata array)
curl -fsS "${GW_BASE_URL}/v1/tasks/${TASK_ID}/artifacts" \
  -H "Authorization: Bearer ${GW_APP_KEY}"

# 2. Download an artifact by its FileMetadata id
curl -fsS "${GW_BASE_URL}/v1/files/${ARTIFACT_FILE_ID}/content" \
  -H "Authorization: Bearer ${GW_APP_KEY}" \
  -o artifact.bin
```

---

## 13. The Typed `task.error` Object and Every `error_code`

When a task ends in `failed`, `timed_out`, or `cancelled`, `task.error` carries a structured error object (defined in `internal/tasks/task_error.go` and `internal/tasks/worker.go`). **Always branch on `error_code`, never on `message`.**

### Fields on `task.error`

| Field | Type | Always present? | Meaning |
| --- | --- | --- | --- |
| `error_code` | `string` | Yes (except `worker_lost`) | Stable machine-readable failure identifier |
| `stage` | `string` | Yes (except `worker_lost`) | `"routing"`, `"input_preparation"`, `"workspace_preparation"`, `"request_validation"`, `"engine_execution"`, or `"output_validation"` |
| `message` | `string` | Yes | Human-readable, credential-redacted diagnostic text |
| `retryable` | `boolean` | Yes (except `worker_lost`) | Whether retrying may succeed without changing inputs/config |
| `recovery` | `string` | Yes (except `worker_lost`) | Suggested action for caller or gateway operator |
| `request_id` | `string` | Yes (except `worker_lost`) | Task ID for log correlation |
| `engine` | `string` | When an engine ran | Engine name (e.g., `codex`, `claude_code`) |
| `exit_code` | `integer` | When CLI exited non-zero | Non-zero process exit status |
| `retry_after_seconds` | `integer` | When cooling down | Seconds until gateway cooldown expires |
| `retry_after_source` | `string` | With `retry_after_seconds` | `"gateway_cooldown"` |
| `type` | `string` | On routing/`worker_lost` errors | Set on `session_account_unavailable`, `no_eligible_account`, and `worker_lost` |

### Every `error_code`

| `error_code` | `stage` | `retryable` | Cause & Caller Action |
| --- | --- | --- | --- |
| `timeout` | `engine_execution` | `true` | Execution exceeded the profile timeout or engine deadline. Retry with smaller input or ask the operator for a higher profile `timeout_s`. |
| `cancelled` | `engine_execution` | `false` | Task was cancelled (`POST /v1/tasks/{id}/cancel` or `DELETE /v1/tasks/{id}`). Submit a new task if still needed. |
| `workspace_error` | `workspace_preparation` | `false` | Workspace path invalid/disallowed, `.git/HEAD` missing/not detached, `source_revision` mismatch, isolated copy failed, or untrusted project config. Fix workspace checkout/revision before retrying. |
| `rate_limited` | `engine_execution` | `true` | Upstream provider/CLI rate limit. Wait `retry_after_seconds` (if present) before retrying. |
| `auth` | `engine_execution` | `false` | Engine account credentials/login rejected. Gateway operator must re-authenticate or update the account key. |
| `invalid_request` | `request_validation` | `false` | Engine rejected the model, parameters, schema, or context length. Fix request/profile before retrying. |
| `invalid_output` | `output_validation` | `false` | Engine answered, but output did not conform to `output_schema` even after schema-correction retry. Simplify schema or instructions. |
| `engine` | `engine_execution` | `false` | Engine returned no final result or custom CLI exited non-zero (not classified as auth/rate-limit). Inspect task events (`GET /v1/tasks/{id}/events`). |
| `unknown` | `engine_execution` | `false` (`true` on transient network errors) | Unclassified engine/runner failure. Inspect task events; retry if `retryable` is `true`. |
| `input_unavailable` | `input_preparation` | `false` | A referenced `file_ids` input file was deleted, expired, or unreadable before execution started. Re-upload input files and submit a new task. |
| `profile_unavailable` | `routing` | `false` | The requested `profile` no longer exists when dequeued. Submit a new task with a valid profile. |
| `session_account_unavailable` | `routing` | `true` | The account pinned to the `session_id` is disabled, down, in cooldown, or at capacity. Retry later or start a new session. |
| `no_eligible_account` | `routing` | `true` if all skips are temporary (`at_capacity`/`cooldown`), else `false` | No allowed account could run the task within timeout. If `retryable` is `true`, wait `retry_after_seconds` and retry; otherwise ask operator to inspect accounts. |

> **Edge case (`worker_lost`):** If the gateway worker crashes and loses heartbeats 3 consecutive times (`attempt >= 3`), the task is marked `failed` with `{"type": "worker_lost", "message": "The worker stopped while running this task, and no attempts are left."}` without an `error_code` field. Read `error.error_code ?? error.type` when normalizing errors.
