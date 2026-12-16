# ai-gateway API Reference

The gateway exposes two HTTP APIs (default listen address `:8080`), plus an embedded admin web console at `/console/` (`GET /console` redirects `307` to `/console/`):

- **Public API (`/v1/*`):** used by client applications with an application API key.
- **Admin API (`/admin/v1/*`):** used by operators to manage accounts, sign-ins, applications, keys, profiles, usage, tasks, and system status.

The machine-readable OpenAPI 3.1 specification in [`api/openapi.yaml`](../api/openapi.yaml) covers 100% of `/healthz`, `/readyz`, `/v1/*`, and `/admin/v1/*` routes and is verified against the Go router and generated TypeScript client (`./scripts/openapi-check.sh`).

---

## Authentication

### Application keys (`/v1/*`)

Send an application key in the `Authorization` header:

```http
Authorization: Bearer gwk_app_xxxx
```

Keys are issued per application via `POST /admin/v1/applications/{id}/keys`. A key can carry its own `rate_limit_per_minute` (default `0`, unlimited), enforced independently of the application's `max_inflight`; over-limit submissions return `429 rate_limited` with `error.details.limit` and `retry_after_seconds`. Issued keys start with `gwk_` followed by 64 hex characters (the middleware rejects keys that do not start with `gwk_` or are shorter than 12 characters). Requests return `401 unauthorized` when:

- The `Authorization: Bearer ` header is missing (`"application key required"`).
- The key has the wrong prefix or length, does not match an active key, is revoked, or belongs to a disabled application (`"invalid application key"`).

Every `/v1/*` request only routes to accounts in that application's allowlist (`PUT /admin/v1/applications/{id}/accounts`).

### Admin token (`/admin/v1/*`)

Send the contents of `GW_ADMIN_TOKEN_FILE` (with Compose, `deploy/compose/secrets/admin-token`) as a Bearer token:

```http
Authorization: Bearer gw_admin_xxx
```

Missing or mismatched tokens return `401 unauthorized` (`"admin token required"`).

```sh
curl -fsS http://localhost:8080/v1/models \
  -H "Authorization: Bearer gwk_app_xxxx"
```

---

## Operations endpoints

These are unauthenticated and sit outside `/v1` and `/admin/v1`.

| Method | Path | Description | Status |
|---|---|---|---|
| `GET` | `/healthz` | Liveness; answers without touching a dependency | `200 OK` |
| `GET` | `/readyz` | Readiness: PostgreSQL, plus the worker heartbeat when `GW_READY_REQUIRE_WORKER` is set | `200 OK` or `503 Service Unavailable` |

See [OPERATIONS.md](OPERATIONS.md) for the response shape, shutdown and retention behaviour.

```sh
curl -fsS http://localhost:8080/readyz
```

---

## Tasks

Tasks run instructions against a named routing profile, either asynchronously or with long-polling (`?wait=0..120`).

| Method | Path | Description | Success Status |
|---|---|---|---|
| `POST` | `/v1/tasks` | Submit a task (optional `?wait=0..120` and `Idempotency-Key`) | `202 Accepted` or `200 OK` |
| `GET` | `/v1/tasks/{id}` | Fetch task status, result, or error | `200 OK` |
| `GET` | `/v1/tasks/{id}/artifacts` | List files saved from the task's `/out` directory | `200 OK` |
| `GET` | `/v1/tasks/{id}/events` | Stream Server-Sent Events (`Last-Event-ID` supported) | `200 OK` |
| `POST` | `/v1/tasks/{id}/input` | Send `{"text":"..."}` to a running interactive custom task | `202 Accepted` |
| `DELETE` | `/v1/tasks/{id}` | Cancel a `queued` or `running` task | `200 OK` |

### Request body (`POST /v1/tasks`)

| Field | Type | Required | Notes |
|---|---|---|---|
| `profile` | `string` | Yes | Must match an existing profile name (`400 invalid_profile`). |
| `input.instructions` | `string` | Yes | Non-whitespace prompt (`400 invalid_task` if blank). |
| `input.workspace` | `string` | No | Relative path mounted at `/workspace`. Requires a configured workspace root and `allow_workspaces: true` on the application (`403 workspace_not_allowed`); must be a relative path with no `..` that resolves via symlinks to an existing directory inside the root (`400 invalid_workspace`). Read-only unless `workspace_write` is true. |
| `input.workspace_write` | `boolean` | No | Mount the workspace writable. Requires `input.workspace`, `GW_WORKSPACE_RW_ROOT`, and `allow_workspace_writes: true` on the application (`403 workspace_write_not_allowed`). The path then resolves only under the writable root. |
| `input.workspace_copy` | `boolean` | No | Give the agent a writable **copy** of the workspace instead of the host directory. Requires `input.workspace` and `allow_workspace_writes: true`, but no writable root; cannot combine with `workspace_write`. Changes come back as `changes.diff` and `changes.txt` artifacts. |
| `input.files` | `array` | No | Inline UTF-8 files `{"name": "path/file.txt", "text": "..."}` mounted read-only under `/workspace`. Total `text` size across all files in a task must not exceed 1 MiB (`413 files_too_large`). |
| `input.file_ids` | `array` | No | IDs returned by `POST /v1/files`; files must belong to the calling application and be input files. They are mounted read-only under `/workspace`; duplicate workspace names return `400 duplicate_file_name`. |
| `output_schema` | `any JSON` | No | Written to `/workspace/.gw-output-schema.json` for structured output. |
| `session_id` | `string` | No | Session ID from `POST /v1/sessions` (must belong to the calling application and match `profile`). |

- **Workspace copy mode:** `workspace_copy` resolves the source under the read-only root (falling back to `GW_WORKSPACE_RW_ROOT`), copies it into a task-owned directory, mounts the copy writable, and after the run writes `changes.diff` (unified diff for text files) and `changes.txt` (status and path) to `/out`. `.git` is excluded from the diff. The host directory is never writable.
- **Admission:** an application's `max_inflight` caps queued plus running tasks. At the cap, submission returns `429 rate_limited` with `Retry-After`; idempotent replays still return their existing task.
- **Idempotency:** Passing `Idempotency-Key` scopes deduplication to `(application_id, idempotency_key)`. Reusing the same key with an identical body returns the existing task (`200 OK`, or `202 Accepted` if `?wait=` expires while still active). Reusing the key with a different body returns `409 idempotency_conflict`.
- **Events (`GET /v1/tasks/{id}/events`):** Streams `queued`, `attempt_started`, `delta`, `message`, `reasoning`, `tool_call`, `tool_result`, `question`, `input`, `usage`, `attempt_failed`, `requeued`, `result`, `failed`, `timed_out`, and `cancelled` events until the client disconnects.
  - `tool_call` data is `{"id","name","input"}`; `input` depends on the engine (Codex `command_execution`/`mcp_tool_call`/`web_search`/`file_change`, Claude Code tool name and arguments).
  - `tool_result` data is `{"id","name","input","output","exit_code"?,"is_error"?}` for Codex, or `{"id","output","is_error"?}` for Claude Code.
  - `reasoning` data is `{"text"}`.
  - `question` data is `{"text"}`; answer it with `POST /v1/tasks/{id}/input` when the profile uses an interactive custom CLI. `input` records the accepted text. Tool input/output and reasoning text are capped at 4 KiB (with a `(truncated)` suffix) and credential-redacted before storage. `attempt_failed` carries `error` and a classified `kind`: `auth`, `rate_limited`, `timeout`, `invalid_request`, `engine`, or `unknown`. Only `auth` and `rate_limited` cool the account down and try the next candidate.
- `result.files` lists `{ "name", "size" }` items written under `/out`; `GET /v1/tasks/{id}/artifacts` returns stored artifact metadata, and each artifact can be downloaded through `GET /v1/files/{id}/content`.

```sh
curl -fsS -X POST "http://localhost:8080/v1/tasks?wait=60" \
  -H "Authorization: Bearer gwk_app_xxxx" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: task-example-1" \
  -d '{
    "profile": "chat-fast",
    "input": {
      "instructions": "Summarize notes.txt in two bullets.",
      "files": [{"name": "notes.txt", "text": "Gateway routes tasks across accounts."}]
    }
  }'
```

---

## Additions for reliable execution

| Method | Path | Description |
|---|---|---|
| `POST` | `/v1/tasks/{id}/cancel` | Idempotent cancel. Returns the task even if it already finished. `DELETE /v1/tasks/{id}` is unchanged. |
| `GET` | `/v1/profiles/{profile}/capabilities` | Targets, their availability, capabilities and limits for the calling application. |
| `POST` | `/v1/sessions/{id}/messages` | Append a turn: body `{"input": {...}, "output_schema": {...}}`. |
| `GET` | `/v1/sessions/{id}` | Now includes `context_version` and up to 100 `turns`. |
| `GET` | `/v1/tasks/{id}/events?cursor=N` | Resume after event `N`, like `Last-Event-ID`. |

`input.workspace_revision` is an accepted alias of `input.source_revision`. Typed task errors are
described in the [consumer guide](CONSUMER-GUIDE.md); upgrade notes are in
[release operations](RELEASE-OPERATIONS.md).

---

## Sessions

Sessions keep multi-turn CLI agent conversations on the same pinned engine, account, and Docker state volume across turns. Sessions are private to the application that created them.

| Method | Path | Description | Success Status |
|---|---|---|---|
| `POST` | `/v1/sessions` | Create a session for a `profile`, optionally pinning a `workspace` | `201 Created` (`{"id": "..."}`) |
| `GET` | `/v1/sessions/{id}` | Inspect session state (`engine`, `account_id`, `agent_session_id`, `workspace`, timestamps) | `200 OK` |
| `DELETE` | `/v1/sessions/{id}` | Queue volume cleanup (`202`) or delete immediately (`204`) | `202 Accepted` or `204 No Content` |

- **Create body:** `profile` is required. `workspace`, `workspace_write` and `workspace_copy` pin the working directory the conversation runs over, with the same rules and permissions as a task's `input.workspace` (`allow_workspaces`, plus `allow_workspace_writes` for write/copy; `workspace_copy` and `workspace_write` are mutually exclusive).
- **Running turns:** Pass `session_id` to `POST /v1/tasks` (with the same `profile`), or pass `X-Session-Id` / `user` to `POST /v1/chat/completions` when targeting an agent profile. The first turn pins `engine`, `account_id`, and `agent_session_id`.
- **Workspace inheritance:** a task with a session but no `input.workspace` uses the session's workspace, and stores the effective workspace on the task (visible in task traces). A task may supply the workspace on the first turn, which pins it to the session. Later turns that name a different workspace fail with `400 workspace_session_mismatch`; omit the field to inherit.
- **Deletion:** In the standard `gw serve` process (which has no Docker socket), `DELETE /v1/sessions/{id}` marks the session for removal and returns `202 Accepted` with `{"status": "deleting"}` while the worker cleans up the volume on its 5-second loop. Returns `404 not_found` if missing, owned by another application, or busy with active tasks.
- **Retention:** Idle sessions expire after `GW_SESSION_RETENTION` (default `168h` / 7 days).

```sh
SESSION_ID=$(curl -fsS -X POST http://localhost:8080/v1/sessions \
  -H "Authorization: Bearer gwk_app_xxxx" \
  -H "Content-Type: application/json" \
  -d '{"profile":"chat-fast"}' | jq -r .id)

curl -fsS -X POST "http://localhost:8080/v1/tasks?wait=60" \
  -H "Authorization: Bearer gwk_app_xxxx" \
  -H "Content-Type: application/json" \
  -d "{\"profile\":\"chat-fast\",\"session_id\":\"${SESSION_ID}\",\"input\":{\"instructions\":\"Remember the code word: cedar.\"}}"

curl -fsS http://localhost:8080/v1/sessions/"${SESSION_ID}" \
  -H "Authorization: Bearer gwk_app_xxxx"

curl -fsS -X DELETE http://localhost:8080/v1/sessions/"${SESSION_ID}" \
  -H "Authorization: Bearer gwk_app_xxxx"
```

---

## Files

Files are stored content-addressed on disk (`GW_FILES_DIR`, default `/data/files`) with ownership metadata in PostgreSQL. Files are scoped to the owning application (other applications receive `404 not_found`).

| Method | Path | Description | Success Status |
|---|---|---|---|
| `POST` | `/v1/files` | Upload one or more `multipart/form-data` files | `201 Created` (`[{"id", "name", "size"}]`) |
| `GET` | `/v1/files/{id}` | Get file metadata (`sha256`, `content_type`, `kind`, `expires_at`, ...) | `200 OK` |
| `GET` | `/v1/files/{id}/content` | Download raw file bytes as an attachment | `200 OK` |
| `DELETE` | `/v1/files/{id}` | Delete application file metadata reference | `204 No Content` |

- Filenames are sanitized to safe basenames, and `content_type` is detected from the first 512 bytes.
- Note: `POST /v1/tasks` currently accepts inline `input.files` (`{name, text}`) rather than uploaded file IDs.

```sh
FILE_ID=$(curl -fsS -X POST http://localhost:8080/v1/files \
  -H "Authorization: Bearer gwk_app_xxxx" \
  -F "files=@notes.txt" | jq -r '.[0].id')

curl -fsS http://localhost:8080/v1/files/"${FILE_ID}" \
  -H "Authorization: Bearer gwk_app_xxxx"

curl -fsS http://localhost:8080/v1/files/"${FILE_ID}"/content \
  -H "Authorization: Bearer gwk_app_xxxx" -o downloaded.txt

curl -fsS -X DELETE http://localhost:8080/v1/files/"${FILE_ID}" \
  -H "Authorization: Bearer gwk_app_xxxx"
```

---

## Images and Audio

Both endpoints route a profile to an `openai` or `openai_compatible` account and call its
`config.base_url` **directly** (not through Bifrost). This supports any OpenAI-compatible image or
transcription endpoint. `config.extra_headers` is applied to the provider request.

| Method | Path | Description |
|---|---|---|
| `POST` | `/v1/images/generations` | OpenAI-compatible image generation; body is forwarded with `model` replaced by the target model |
| `POST` | `/v1/audio/transcriptions` | Multipart OpenAI-compatible transcription; `file` and form fields are forwarded, `model` replaced |

```sh
curl -fsS -X POST http://localhost:8080/v1/images/generations \
  -H "Authorization: Bearer gwk_app_xxxx" -H "Content-Type: application/json" \
  -d '{"model":"images","prompt":"a lighthouse at dusk","size":"1024x1024"}'

curl -fsS -X POST http://localhost:8080/v1/audio/transcriptions \
  -H "Authorization: Bearer gwk_app_xxxx" \
  -F model=whisper -F file=@meeting.mp3
```

The provider response (status and body) is passed through. Requests are recorded in the usage log
as `image`/`audio`; token usage and cost are not reported by these APIs. Anthropic and Gemini image
APIs are not covered by this OpenAI-compatible path.

## Models (Chat & Embeddings)

Model requests use OpenAI-compatible endpoints where `model` is a **gateway profile name**. Model engines (`openai`, `anthropic`, `gemini`, `ollama`, `openai_compatible`) run through the optional Bifrost sidecar (`GW_BIFROST_URL`); CLI agent engines (`codex`, `claude_code`, `agy`, `custom`) run through the task queue. Configure a custom CLI with [CUSTOM-ENGINES.md](CUSTOM-ENGINES.md).

### `POST /v1/chat/completions`

| Field / Header | Type | Required | Notes |
|---|---|---|---|
| `model` | `string` | Yes | Configured profile name. |
| `messages` | `array` | Yes | Non-empty list of `{"role": "system" \| "user" \| "assistant" \| "developer" \| "tool", "content": "..."}`. `content` may be a string or an array of OpenAI content blocks, which are forwarded unchanged to model engines (this is how `cache_control` prompt-cache markers are passed). Assistant messages may carry `tool_calls`; tool results carry `tool_call_id` (and optionally `name`). |
| `stream` | `boolean` | No | Default `false`. When `true`, streams `text/event-stream` chunks ending with `data: [DONE]`. |
| `max_tokens` | `integer` | No | Forwarded to Bifrost for model engines; ignored on agent task execution. |
| `tools` | `array` | No | OpenAI function tools, forwarded to Bifrost. Requires a model-engine target. |
| `tool_choice` | `string \| object` | No | Forwarded with `tools`. |
| `parallel_tool_calls` | `boolean` | No | Forwarded with `tools`. |
| `response_format` | `object` | No | `{"type":"text" \| "json_object" \| "json_schema", ...}`. Structured types require a model-engine target. |
| `temperature`, `top_p`, `stop`, `seed`, `stream_options` | passthrough | No | Forwarded to Bifrost for model engines. |
| `user` | `string` | No | Fallback session ID for direct agent execution when `X-Session-Id` is not set. |
| `X-Session-Id` (header) | `string` | No | Session ID for direct agent execution (takes precedence over `user`). |
| `x-bf-prompt-cache-auto-inject` (header) | `boolean` | No | `true` or `false`; overrides Bifrost's per-provider prompt-cache auto-injection for this request. Only effective when the account's provider has a `prompt_cache` configuration. |

- Tool calls are returned as OpenAI `choices[].message.tool_calls` with `finish_reason: "tool_calls"`; when streaming, fragments arrive as `choices[].delta.tool_calls` and the final chunk carries `finish_reason: "tool_calls"`.
- Prompt caching: content blocks and `cache_control` markers are forwarded to Bifrost, and cache counters come back in `usage.prompt_tokens_details` as `cached_read_tokens` and `cached_write_tokens`. Agent targets accept text content only; a non-text block returns `400 unsupported_content`.
- Tools and structured response formats need a model-engine target. If the profile only resolves to a CLI agent, the request returns `400 unsupported_feature` rather than silently ignoring them.
- When a model engine fails with HTTP `429`, `5xx`, or a transport error (before streaming bytes are written), the gateway puts that account in cooldown and retries the next eligible target, including falling back to an agent target if configured in the profile.
- Agent execution waits up to 10 minutes. `usage` is omitted when token counts are not reported.

### `POST /v1/embeddings`

Generates embeddings through Bifrost for a profile backed by a model engine.

| Field | Type | Required | Notes |
|---|---|---|---|
| `model` | `string` | Yes | Profile name with an eligible model-engine target. |
| `input` | `string \| string[]` | Yes | Single string or non-empty array of strings. |

Returns `400 unsupported_capability` if the selected target is an agent engine, or `503 model_unavailable` if Bifrost is not configured.

### `GET /v1/models`

Returns `{ "object": "list", "data": [{ "id": "<profile>", "object": "model", "owned_by": "ai-gateway" }] }` for profiles allowed for the calling application. When Bifrost is not configured, profiles without an allowed agent target are excluded.

```sh
curl -fsS -X POST http://localhost:8080/v1/chat/completions \
  -H "Authorization: Bearer gwk_app_xxxx" \
  -H "Content-Type: application/json" \
  -d '{"model":"chat-fast","messages":[{"role":"user","content":"Hello"}],"max_tokens":256}'

curl -fsS -X POST http://localhost:8080/v1/embeddings \
  -H "Authorization: Bearer gwk_app_xxxx" \
  -H "Content-Type: application/json" \
  -d '{"model":"embeddings","input":["hello world"]}'
```

---

## Account Sign-In

Accounts authenticate using one of three methods: `subscription` (`codex`, `claude_code`, `agy`), `api_key` (any engine except local keyless endpoints; CLI engines receive it through
`OPENAI_API_KEY`, `ANTHROPIC_API_KEY` or `GEMINI_API_KEY`, overridable with `config.api_key_env`;
`custom` requires `config.api_key_env`), `subscription` for a `custom` CLI with `config.login_command`, or `none` (local `ollama`/`openai_compatible` endpoints, or a `custom` CLI that authenticates another way).

### Interactive subscription login (`codex`, `claude_code`)

| Method | Path | Description | Success Status |
|---|---|---|---|
| `POST` | `/admin/v1/accounts/{id}/login` | Start interactive CLI login in a worker container | `202 Accepted` (`{"session": {...}}`) |
| `GET` | `/admin/v1/logins/{sid}` | Poll login session (`status`, `verification_url`, `user_code`, `output`) | `200 OK` |
| `POST` | `/admin/v1/logins/{sid}/input` | Send a single line (`{"text": "..."}`, no `\r`/`\n`) to stdin | `204 No Content` |
| `DELETE` | `/admin/v1/logins/{sid}` | Cancel an active login session | `204 No Content` |

Login session `status` values: `requested`, `pending`, `waiting_for_user`, `succeeded`, `failed`, `expired`, `cancelled`.

### API key credentials & health checks

| Method | Path | Description | Success Status |
|---|---|---|---|
| `POST` | `/admin/v1/accounts/{id}/credentials` | Store encrypted `{"api_key": "..."}` (syncs Bifrost for model engines) | `200 OK` (`{"status": "configured"}`) |
| `DELETE` | `/admin/v1/accounts/{id}/credentials` | Clear `api_key` or queue CLI logout for `subscription` accounts | `204 No Content` |
| `POST` | `/admin/v1/accounts/{id}/test` | Queue an account health check on the worker | `202 Accepted` (`{"status": "queued"}`) |
| `GET` | `/admin/v1/accounts/{id}/models` | Read discovered models, last refresh time, and the latest refresh error | `200 OK` |
| `POST` | `/admin/v1/accounts/{id}/models/refresh` | Queue a hardened, isolated CLI catalog refresh | `202 Accepted` |
| `GET` | `/admin/v1/models?engine=codex` | List visible models offered by enabled accounts, including effort, speed, and account options | `200 OK` |

```sh
curl -fsS -X POST http://localhost:8080/admin/v1/accounts/ACCT_ID/login \
  -H "Authorization: Bearer gw_admin_xxx"

curl -fsS -X POST http://localhost:8080/admin/v1/accounts/ACCT_ID/credentials \
  -H "Authorization: Bearer gw_admin_xxx" \
  -H "Content-Type: application/json" \
  -d '{"api_key":"sk-example-xxx"}'
```

---

## Admin

All `/admin/v1/*` endpoints require the admin Bearer token.

### Accounts

| Method | Path | Description | Success Status |
|---|---|---|---|
| `GET` | `/admin/v1/accounts` | List all accounts ordered by `created_at` | `200 OK` |
| `POST` | `/admin/v1/accounts` | Create an account (`created_at` is `null` in response) | `201 Created` |
| `PUT` | `/admin/v1/accounts/{id}` | Replace/update an account and sync Bifrost if applicable | `200 OK` |
| `DELETE` | `/admin/v1/accounts/{id}` | Delete an account (`409 account_in_use` if referenced) | `204 No Content` |
| `GET` | `/admin/v1/accounts/{id}/details` | Account record, assigned apps, last 20 requests, active tasks, expiry, last check, engine version | `200 OK` |

Supported `engine` values: `codex`, `claude_code`, `agy`, `custom`, `openai`, `anthropic`, `gemini`, `ollama`, `openai_compatible`.
Local `ollama` and `openai_compatible` accounts require `config.base_url` (valid `http://` or `https://` URL).

### Applications & Keys

| Method | Path | Description | Success Status |
|---|---|---|---|
| `GET` | `/admin/v1/applications` | List applications ordered by `name` | `200 OK` |
| `POST` | `/admin/v1/applications` | Create an application | `201 Created` |
| `PUT` | `/admin/v1/applications/{id}` | Update an application | `200 OK` |
| `DELETE` | `/admin/v1/applications/{id}` | Delete an application (`409 application_in_use` if referenced) | `204 No Content` |
| `GET` | `/admin/v1/applications/{id}/details` | Application (including webhook URL and whether a signing secret is set), allowed accounts, key metadata (including revoked), 7-day volume, last activity | `200 OK` |
| `PUT` | `/admin/v1/applications/{id}/webhook` | Set the task-event callback URL and signing secret (secret is write-only) | `200 OK` |
| `DELETE` | `/admin/v1/applications/{id}/webhook` | Remove the callback URL and signing secret | `204 No Content` |
| `POST` | `/admin/v1/applications/{id}/keys` | Issue a new `gwk_...` key (plaintext returned once); optional `{"rate_limit_per_minute": 0}` | `201 Created` |
| `GET` | `/admin/v1/applications/{id}/keys` | List active (non-revoked) keys (`id`, `prefix`, `rate_limit_per_minute`) | `200 OK` |
| `PATCH` | `/admin/v1/keys/{id}` | Change an active key's `{"rate_limit_per_minute": N}` (`0` disables) | `200 OK` |
| `DELETE` | `/admin/v1/keys/{id}` | Revoke a key | `204 No Content` |
| `GET` | `/admin/v1/applications/{id}/accounts` | List allowed account IDs (`{"account_ids": [...]}`) | `200 OK` |
| `PUT` | `/admin/v1/applications/{id}/accounts` | Replace allowed account IDs (body: `["acct1", ...]` or `{"account_ids": ["acct1", ...]}`) | `200 OK` |

Application payloads accept and return `allow_workspaces` (`boolean`, default `false`), `allow_workspace_writes` (`boolean`, default `false`, requires `allow_workspaces`), `max_inflight` (`integer >= 0`, default `0`), `priority` (`integer 1-4`, default `2`), `budget_usd` (`number >= 0`, default `0` = no budget) and `budget_alert_pct` (`integer 1-100`, default `80`) on create (`POST /admin/v1/applications`) and update (`PUT /admin/v1/applications/{id}`). Omitted fields keep their stored values on update. Application details include `budget_spent_usd` for the current UTC month and `budget_remaining_usd` when a budget is set.

- `max_inflight` caps queued plus running tasks for this application. `0` inherits `GW_APP_MAX_INFLIGHT`, and `0` there means unlimited.
- `priority` is the queue priority: `1` is fetched before `2`, `2` before `3`, and `4` last. Use `3` or `4` for batch clients.
- On update, omitted `max_inflight` and `priority` keep their stored values.
- At the cap, `POST /v1/tasks` and `POST /v1/chat/completions` return `429 rate_limited` with `Retry-After` and the limit in `error.details`.

#### Budgets

An application can cap its monthly spend and alert before the cap:

- `budget_usd` is the limit for the current UTC calendar month. Spend is the sum of `requests.cost_usd`; tasks that ran on a subscription account normally record no cost, so budgets primarily bound model-engine and API-key spend.
- When spend reaches the budget, `POST /v1/tasks` and `POST /v1/chat/completions` return `429 budget_exceeded` with `error.details` = `{budget_usd, spent_usd, period}`. Idempotent replays are unaffected.
- When spend first reaches `budget_alert_pct` of the budget in a month, the gateway sends one `budget.alert` to the application's webhook. The alert is sent at most once per application per month.
- `budget_usd: 0` disables the budget; `budget_alert_pct` defaults to `80`.

```sh
curl -fsS -X PUT http://localhost:8080/admin/v1/applications/APP_ID \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"my-app","budget_usd":100,"budget_alert_pct":80}'
```

#### Webhooks

An application can receive a signed `POST` when one of its tasks reaches a terminal state. Set it with:

```sh
curl -fsS -X PUT http://localhost:8080/admin/v1/applications/APP_ID/webhook \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com/hooks/gateway","secret":"a-long-shared-secret"}'
```

- Only `https` and public hosts are accepted by default; `GW_WEBHOOK_ALLOW_PRIVATE=true` also permits `http` and private/loopback hosts (for a receiver on the same network). Credentials in the URL and redirects are refused.
- The secret is write-only. Omit `secret` on later `PUT`s to keep the stored one; the response is `{"url": "...", "secret_set": true}`. The application details include `webhook_url` and `webhook_secret_set`.
- Headers: `X-Gateway-Event` (`task.succeeded`, `task.failed`, `task.timed_out`, `task.cancelled`, `budget.alert`), `X-Gateway-Task-Id` (task events only), `X-Gateway-Timestamp` (Unix seconds) and `X-Gateway-Signature: sha256=<hex>`.
- The signature is `HMAC-SHA256(secret, "<timestamp>.<body>")`. Compare it in constant time and reject timestamps outside a few minutes to prevent replay.
- Body for task events: `{"event", "task_id", "application_id", "profile", "status", "result"?, "error"?, "finished_at"?}`. `budget.alert` sends `{"event", "application_id", "budget_usd", "spent_usd", "alert_pct", "period"}`.
- Delivery is at-least-once. Transport errors, `429` and `5xx` retry up to 5 attempts; other `4xx` responses stop retrying. Make the receiver idempotent on `task_id` + `event`.

### Profiles

| Method | Path | Description | Success Status |
|---|---|---|---|
| `GET` | `/admin/v1/profiles` | List profiles and ordered `targets` | `200 OK` |
| `POST` | `/admin/v1/profiles` | Create a profile (`kind`: `"agent"` \| `"model"`) | `201 Created` |
| `PUT` | `/admin/v1/profiles/{id}` | Replace a profile and its `targets` | `200 OK` |
| `DELETE` | `/admin/v1/profiles/{id}` | Delete a profile | `204 No Content` |

A profile can carry an optional agent execution policy, making it an agent preset as well as a routing preset:

| Field | Values | Effect |
| --- | --- | --- |
| `policy.sandbox` | `""`, `read-only`, `workspace-write`, `danger-full-access` | Codex sandbox mode. Empty keeps the default `danger-full-access` inside the task container. |
| `policy.allowed_tools` | array of tool names, at most 32 | Claude Code `--allowedTools`. Empty keeps the default `Read,Glob,Grep`. |

The policy is validated on save (unknown fields are rejected) and forwarded to the CLI agent. An update that omits `policy` keeps the stored one. The container remains the isolation boundary either way. Example:

```json
{"name":"review-safe","kind":"agent","timeout_s":900,
 "policy":{"sandbox":"read-only","allowed_tools":["Read","Glob","Grep"]},
 "targets":[{"engine":"codex","model":"gpt-5-codex"}]}
```

Each profile target can set `effort`, `speed` (`standard` or `fast`), and `allow_custom_model` (Claude Code only). A target with `engine: "custom"` accepts any non-empty model label; see [CUSTOM-ENGINES.md](CUSTOM-ENGINES.md). When a catalog exists for an engine, profiles are checked against its models, supported efforts, and speed tiers. Successful sign-in triggers a catalog refresh; catalogs are also refreshed daily and on request. Failed refreshes preserve the last successful catalog and expose the error through the account models endpoint.

### Usage, Requests, Tasks, Activity & Overview

| Method | Path | Description | Success Status |
|---|---|---|---|
| `GET` | `/admin/v1/usage` | Aggregated counts (`application`, `account`, `engine`, `profile`, `from`, `to`) | `200 OK` |
| `GET` | `/admin/v1/usage/profiles` | Per-profile aggregates for a range: requests, failures, success rate, average/p50/p95 latency, tokens, cached tokens, cost (`application`, `engine`, `from`, `to`) | `200 OK` |
| `GET` | `/admin/v1/requests` | Paginated request log (`application`, `account`, `engine`, `profile`, `from`, `to`, `limit`, `offset`) | `200 OK` |
| `GET` | `/admin/v1/requests/{id}` | Request metadata (including cached input tokens) and, when `GW_TRACE_BODIES` is enabled, captured request messages and response text | `200 OK` |
| `GET` | `/admin/v1/sessions` | Paginated CLI sessions (`application`, `limit`, `offset`), with application/account names and busy state | `200 OK` |
| `DELETE` | `/admin/v1/sessions/{id}` | Queue removal of an idle session (`409 session_busy` while a turn runs) | `202 Accepted` |
| `GET` | `/admin/v1/tasks` | Paginated task list (`status`, `application`, `account`, `profile`, `from`, `to`, `limit`, `offset`) | `200 OK` |
| `GET` | `/admin/v1/tasks/{id}` | Complete request, chronological timeline, attempt details, final response, artifacts, and redacted events | `200 OK` |
| `GET` | `/admin/v1/tasks/{id}/files/{fileID}` | View or download an input file or artifact for this task using administrator access | `200 OK` |
| `POST` | `/admin/v1/tasks/{id}/cancel` | Cancel a `queued` or `running` task (`{"task": ...}`) | `200 OK` |
| `GET` | `/admin/v1/activity/series` | Bucketed request/token series (`bucket=hour\|day`, `from`, `to`, `limit`, `offset`) | `200 OK` |
| `GET` | `/admin/v1/overview` | Summary metrics, worker/Bifrost status, and paginated `issues` (`from`, `to`, `limit`, `offset`) | `200 OK` |

### System

| Method | Path | Description | Success Status |
|---|---|---|---|
| `GET` | `/admin/v1/engines` | Engine registry: name, kind, display metadata, capabilities and config schema | `200 OK` |
| `GET` | `/admin/v1/logs` | Persisted structured logs (`limit`, `service`, `level`, `after`, `before`) | `200 OK` |
| `GET` | `/admin/v1/logs/stream` | Server-Sent Events of new logs (`service`, `level`, `Last-Event-ID`/`after`) | `200 OK` |
| `GET` | `/admin/v1/system` | Service health (`gateway`, `worker`, `postgres`), CLI engine versions, worker heartbeat, and effective runtime `config` (workspace roots, retentions, workers, logging, webhook policy) | `200 OK` |
| `POST` | `/admin/v1/system/engines/refresh` | Queue a worker engine version refresh (`{"status": "queued"}`) | `202 Accepted` |

```sh
curl -fsS http://localhost:8080/admin/v1/overview \
  -H "Authorization: Bearer gw_admin_xxx"
```

### Logs

`GET /admin/v1/logs/stream` streams new records as SSE (`event: log`, `id: <log id>`), starting at the
current maximum unless `after`/`Last-Event-ID` is supplied. It sends keep-alive comments every 15s.

`GET /admin/v1/logs` returns up to 1000 persisted records (default 200). Without `after` it returns
newest first; with `after=<id>` it returns only newer records in ascending order, which is the
polling shape. `service` is `gateway` or `worker`, `level` is `debug`, `info`, `warn` or `error`, and
`before=<id>` pages backwards. Only records at or above `GW_LOG_STREAM_LEVEL` (default `warn`) are
stored.

```json
{"limit":200,"logs":[{"id":42,"at":"2026-12-11T01:00:00Z","level":"warn","service":"worker","message":"task retry","attrs":{"task_id":"…"}}]}
```

```sh
curl -fsS "http://localhost:8080/admin/v1/logs?limit=100&service=worker&level=warn" \
  -H "Authorization: Bearer $GW_TOKEN"
```

---

## Errors

Every HTTP response includes an `X-Request-ID` header (32 hex characters). JSON error responses use a single envelope:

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

Common error statuses and types:

- `400`: `invalid_request` (malformed JSON or unknown fields via `DisallowUnknownFields`), `invalid_task`, `invalid_wait`, `invalid_profile`, `invalid_session`, `invalid_account`, `invalid_application`, `invalid_credentials`, `invalid_accounts`, `invalid_filter`, `invalid_multipart`, `invalid_file`, `duplicate_file_name`, `missing_files`, `invalid_workspace`, `workspace_session_mismatch`, `invalid_webhook`, `unsupported_capability`.
- `401`: `unauthorized`.
- `403`: `workspace_not_allowed`, `workspace_write_not_allowed`.
- `404`: `not_found` (missing resource, wrong owning application, or router 404).
- `405`: `method_not_allowed`.
- `409`: `idempotency_conflict`, `account_in_use`, `account_update_conflict`, `application_in_use`, `application_update_conflict`, `login_failed`, `login_input_failed`, `logout_failed`, `health_check_failed`, `task_not_active`.
- `413`: `file_too_large`, `files_too_large`.
- `429`: `rate_limited` (the application is at its in-flight limit; `Retry-After` is set), `budget_exceeded` (the application spent its monthly budget), `model_request_failed` (upstream `429` from Bifrost).
- `500`: `internal`, `queue_error`, `stream_unavailable`, `stream_unsupported`.
- `502`: `task_failed`, `model_request_failed`.
- `503`: `no_eligible_account`, `task_unavailable`, `queue_unavailable`, `session_unavailable`, `session_account_unavailable`, `model_unavailable`, `model_sync_failed`, `login_unavailable`, `webhook_unavailable`, `system_unavailable`.

When streaming `POST /v1/chat/completions` (`stream: true`) fails after `200 OK` headers are sent, the gateway writes an `ErrorEnvelope` JSON line to the stream and flushes.

```sh
curl -i http://localhost:8080/v1/models \
  -H "Authorization: Bearer invalid_key"
```

---

## Limits

| Limit | Default / Range | Notes |
|---|---|---|
| JSON request body | `2 MiB` | Enforced on all JSON endpoints; unknown JSON fields are rejected (`400 invalid_request`). |
| Uploaded file size (`GW_FILE_MAX_BYTES`) | `25 MiB` per file | Enforced by `POST /v1/files` (`413 file_too_large`). |
| Combined multipart upload (`GW_TASK_FILES_MAX_BYTES`) | `200 MiB` | Request body limit is `MaxTaskInputBytes + 8 MiB` (`413 files_too_large`). |
| Inline task files (`POST /v1/tasks`) | `1 MiB` total | Combined UTF-8 byte length across `input.files[].text` (`413 files_too_large`). |
| Task long-poll (`?wait=`) | `0`–`120` seconds | Default `0`; values outside range return `400 invalid_wait`. |
| Chat completion wait timeout | `10` minutes | Agent-backed `/v1/chat/completions` timeout; Bifrost HTTP client timeout is `180s`. |
| Application in-flight tasks (`max_inflight`, `GW_APP_MAX_INFLIGHT`) | `0` (unlimited) | Queued plus running tasks per application; over-limit submissions return `429 rate_limited` with `Retry-After: 5`. |
| Task workers (`GW_TASK_WORKERS`) | `4` (1-10000) | Concurrent tasks per worker process. |
| Admin pagination (`limit`, `offset`) | `limit` `1`–`1000` (default `100`), `offset >= 0` | Invalid values return `400 invalid_filter`. |
| Activity / Overview / Admin tasks range | Max `366` days | RFC 3339 `from` (inclusive) must be before `to` (exclusive). |
| File retention (`GW_FILE_RETENTION`) | `7` days (`168h`) | Metadata expiration window. |
| Session idle retention (`GW_SESSION_RETENTION`) | `7` days (`168h`) | Worker cleans up idle sessions on a 5-second loop. |
| Interactive login session timeout | `15` minutes | Login sessions expire if not completed within 15 minutes. |
| Profile `capability` length | Max `80` chars | Lowercase `[a-z0-9_-]+`. |
| Profile `timeout_s` | `>= 1` (default `600`) | `0` or omitted defaults to `600`. |
| Account `max_concurrency` | `>= 1` (default `1`) | `0` or omitted defaults to `1`; cooldowns escalate `60s`, `120s`, `240s`, capped at `5m`. |

### Per-profile usage

`GET /admin/v1/usage/profiles` groups requests by profile so an application can tell its intelligence steps apart (query rewrite, rerank, answer, judge). Defaults to the last 7 days; `from` and `to` are RFC3339.

```json
{
  "from": "2026-12-04T00:00:00Z",
  "to": "2026-12-11T00:00:00Z",
  "profiles": [
    {
      "profile": "rag-answer",
      "requests": 120,
      "failures": 3,
      "success_rate": 0.975,
      "avg_duration_ms": 1840.5,
      "p50_duration_ms": 1502,
      "p95_duration_ms": 4200,
      "input_tokens": 984000,
      "output_tokens": 61000,
      "cached_read_tokens": 720000,
      "cached_write_tokens": 40000,
      "cost_usd": 12.4
    }
  ]
}
```

Durations are milliseconds, `success_rate` is 0–1, and cached tokens are only recorded for model-engine chat completions.

```sh
curl -fsS "http://localhost:8080/admin/v1/requests?profile=rag-answer&limit=25&offset=0" \
  -H "Authorization: Bearer gw_admin_xxx"
```

## Media size limits

Image, transcription and provider-response sizes are bounded before anything is forwarded. All limits are bytes and are set with environment variables; the default applies when the variable is unset.

| Variable | Default | Applies to |
| --- | --- | --- |
| `GW_MEDIA_JSON_MAX_BYTES` | 2 MiB (2,097,152) | JSON wire size of `/v1/images/generations`, counted after base64 expansion (base64 adds about 33%, so 2 MiB of JSON carries roughly 1.5 MiB of binary data). |
| `GW_MEDIA_AUDIO_MAX_BYTES` | 25 MiB (26,214,400) | One uploaded audio file. The multipart request may carry 1 MiB of form fields on top. |
| `GW_MEDIA_RESPONSE_MAX_BYTES` | 64 MiB (67,108,864) | A provider response. A larger or interrupted response returns `502` (`provider_response_too_large` or `provider_incomplete_response`) and the attempt is recorded as failed; it is never reported as a success. |

A request over its limit returns `413` before any provider call. The error `details` name the limit and the value, for example `{"limit":"GW_MEDIA_AUDIO_MAX_BYTES","limit_bytes":26214400,"unit":"bytes"}`. File contents are never echoed. A request exactly at the limit is accepted. These variables do not change limits on other routes.

## Activity time buckets

`GET /admin/v1/activity/series` buckets in UTC by default, independent of the database session time zone. Pass `timezone=<IANA name>` (for example `Asia/Kolkata`) for local reports; an unknown name returns `400`. Intervals are half-open: `from` is included and `to` is excluded, so an event exactly at `to` belongs to the next interval. Hour buckets are fixed one-hour steps that start on the zone's local hour (a half-hour-offset zone starts at :30 UTC). Day buckets start at local midnight, so a day that crosses a daylight-saving change is 23 or 25 hours long. Empty buckets are returned with zero counts.

## Usage accounting

Every provider attempt writes one usage record with an operation `kind` (`chat`, `embedding`, `image`, `audio`), `units` and `unit` (`tokens`, `input_tokens`, `images`, `audio_bytes`), and a `logical_request_id` shared by all attempts of one HTTP request. A repeated delivery of the same attempt is ignored. `cost_basis` is `unknown` when no price or provider cost is available, which is different from a cost of zero. Image and audio costs are `unknown` because provider media pricing is not tracked; audio is metered in bytes, not minutes. Cached-read and reasoning tokens are treated as parts of the input and output totals, so a request with 1,000 input tokens (400 cached) and 200 output tokens (50 reasoning) reports 1,200 tokens and bills each token once. A failed usage write is logged and counted in the `usage_record_failed` provider-error metric.

## Routing policy: model-only, agent-only and mixed

Every profile has a `routing_mode`: `model_only` (direct model engines only), `agent_only` (CLI agents only) or `mixed`. Profiles that existed before migration 042 are `mixed`, which keeps the legacy behaviour in which a profile may fall back from a model target to an agent target; set an explicit mode on those profiles (`PUT /admin/v1/profiles/{id}` with `routing_mode`) so a fallback can never cross the boundary unnoticed. An application can narrow this further with `execution_modes` (`any`, `model_only`, `agent_only`; admin role, audited as `application.execution_modes_update`). A target runs only if both the profile and the application permit its engine class, which is the intersection of the two.

The eligible targets are recalculated for every attempt, including retries, fallback and session recovery. When the policy removes every target the request fails with `403 routing_policy_denied` and `details.reason = "policy_denied"`. No provider is called and no task or runner job is created. This is distinct from `503 no_eligible_account`, which means the allowed targets are temporarily busy, cooling down or unhealthy and may succeed on retry. Task submission performs the same check before accepting work, and a queued task whose policy changed fails with the same error type.

Not covered yet: per-credential scoping, region limits and per-target tool or workspace restrictions. Those remain controlled by application flags (`allow_workspaces`, `allow_workspace_writes`) and the profile's agent policy.

## Preflight and effective capabilities

`GET /v1/profiles/{profile}/capabilities` now also returns `execution_mode` (`model_only`, `agent_only`, `mixed` or `none`: what the profile and your application policy allow together) and `backends` with the independent readiness of `model_gateway` (direct chat and embeddings), `agent_runner` and `media`. Existing fields are unchanged, so older clients keep working.

`POST /v1/profiles/{profile}/preflight` answers whether a combination can run before you upload anything. Send `{"operation":"chat","features":["structured_output","vision"],"input_bytes":123}`. Operations are `chat`, `embedding`, `image`, `audio` and `task`; features are `structured_output`, `tools`, `vision`, `session`, `workspace_write`, `reasoning_effort` and `streaming`. The whole combination is checked against one eligible target with the same policy as execution. The reply has `status` (`can_run`, `cannot_run` for a permanent mismatch, `cannot_run_now` for a dependency or capacity problem), `eligible_targets`, stable `reasons` (`policy_denied`, `unsupported:<capability>`, `dependency_unavailable:model_gateway`, `temporarily_unavailable`, `operation_not_supported_by_profile`, `input_too_large`) and `backends`. It never charges, creates a task or calls a provider, and returns `404` for a profile your application cannot use, so other tenants' accounts are never revealed. `X-Request-Timeout-Ms` and `Idempotency-Key` are not needed for it.

## Strict structured output

When a chat request promises a shape (`response_format` of `json_object`, or `json_schema` with `"strict": true`) the gateway validates the answer before returning it. A response that does not validate is never returned as a completion. Failures are distinct: `502 invalid_model_output` (not JSON, wrong shape or schema mismatch; `details.location` is a JSON Pointer such as `/2/quantity`, never the value), `502 output_truncated` (finish reason `length`), and `422 model_refusal` (finish reason `content_filter`). The schema dialect is JSON Schema as supported by the task `output_schema` validator; any root type is allowed, including arrays, and values are never coerced (a string is not accepted for an integer). `json_object` checks syntax and that the root is an object. A `json_schema` request without `strict: true` is passed through without a promise. For streams, text deltas are provisional: the stream ends with an error event instead of `[DONE]` when the assembled output does not validate. Tool calls are forwarded with their ids, order and arguments and are never executed by the gateway.

## Responses API (stateless adapter)

`POST /v1/responses` lets the OpenAI Responses client call a gateway profile (`model` is the profile name). It is stateless: nothing is stored and `store` in the reply is always `false`.

| Field | Support |
| --- | --- |
| `instructions` | Sent as the first `system` message. |
| `input` | A string, or ordered messages with `input_text`, `output_text`, `input_image` (URL or data URL, optional `detail`), `function_call` and `function_call_output` items. Content order is preserved. |
| `text.format` | `text`, `json_object`, and `json_schema` (`strict: true` is validated, see Strict structured output). |
| `temperature`, `top_p`, `max_output_tokens` | Mapped; an explicit `0` is preserved. |
| `tools`, `tool_choice`, `parallel_tool_calls` | Function tools only. |
| `input_file`, `input_image` with `file_id` | Exactly one source: a gateway `file_id` from `POST /v1/files` (same application, unexpired, digest verified on every use) or `file_data` as a base64 data URL with `filename`. Allowed types: PDF, plain text, Markdown, CSV, JSON and images; the declared type must match the bytes. Limits: `GW_FILE_MAX_BYTES` per file, `GW_TASK_FILES_MAX_BYTES` combined, and `GW_RESPONSES_MAX_BYTES` (default 32 MiB) for the JSON body, because base64 adds about one third. The bytes are sent inline to whichever provider serves the request, so no provider-side file is created, nothing can be orphaned, and a provider change never sees a foreign or stale id. Invalid inputs fail with `400` and the exact `details.field` before any provider call. |
| `stream` | Events: `response.created`, `response.in_progress`, `response.output_item.added`, `response.content_part.added`, `response.output_text.delta`, `response.output_text.done`, `response.content_part.done`, `response.output_item.done`, then `response.completed` (or `response.incomplete`). A failure sends `error` then `response.failed`. |
| `previous_response_id`, `conversation`, `background`, `prompt`, `include`, `reasoning`, hosted tools | Rejected with `400 unsupported_parameter` and `details.field` naming the field, before any provider call or charge. |

The reply carries `output` items (`message` with `output_text`, and `function_call`), `status`, and `usage` (`input_tokens`, `output_tokens`, `total_tokens`, `input_tokens_details.cached_tokens`). Idempotency, deadlines, budget reservation, routing policy and request correlation behave as for `/v1/chat/completions`, which this route reuses. Stream errors on `/v1/chat/completions` are now framed as `data:` events as well.

Compatibility status: the field matrix above is covered by contract tests against a mock upstream (instruction role, content order, explicit zero sampling values, usage mapping, event order, failure events). `TestOpenAIPythonSDKResponses` additionally runs the real `openai==1.109.1` Python SDK against the adapter (`GW_SDK_TESTS=1`, set in CI): `responses.create` and `responses.stream` parse `output_text`, usage including cached tokens, streamed events and the field-level `unsupported_parameter` error. The TypeScript SDK and the async Python client are not part of CI yet.

## Correlation ids

Send `X-Correlation-ID` (1-128 characters of letters, digits, `.`, `_`, `:`, `-`) on chat, embedding, media, Responses and task calls to group independent calls of one workflow. It is opaque, scoped to your application (another application using the same value cannot read your records), stored with each request and propagated to queued tasks. It never deduplicates requests (use `Idempotency-Key` for that), is not a trace span or request id, and is never a metric label. Invalid values return `400 invalid_correlation_id`.

`GET /v1/correlations/{id}` returns one workflow with its logical `requests`, every `attempt` (fallbacks and retries are separate attempts), `failed_attempts`, token totals, `cost_micros_known`, `attempts_with_unknown_cost`, `billable_attempt_ms` (sum over attempts) and `wall_ms` (first start to last finish, so overlapping work counts once). No prompts, filenames or credentials are returned.

Not yet covered by #29: queue-wait and first-token fields in the console, percentile dashboards, and a console view of this aggregate.

## Embeddings: spaces, batches and failure

An index must only ever hold vectors from one space. A profile may pin that with `embedding_space` (a versioned identifier covering model revision, dimension, normalization and encoding, e.g. `acme-embed-v3:768:l2:float`) and `embedding_dimensions`; each target declares the space it produces in `embedding_space`. Targets whose declared space differs from the profile's pin are never called, even when the dimension matches: if the primary is down and only an incompatible fallback remains the request fails with `409 embedding_space_mismatch` before any vector is returned. The reply carries `embedding_space`, `dimensions` and an `X-Embedding-Space` header. A result whose vector count, indexes or dimensions do not match the request is rejected as `502 invalid_provider_response`.

Batches: `data[i].index` equals the position in `input` (duplicates are embedded and returned individually; the gateway restores input order if a provider reorders). Limits (`GW_EMBEDDING_MAX_ITEMS` 256, `GW_EMBEDDING_MAX_ITEM_BYTES` 64 KiB, `GW_EMBEDDING_MAX_TOTAL_BYTES` 1 MiB) and empty inputs are refused with `400 invalid_embedding_input` and `details.index` naming the offending input, before any provider call or charge. A batch is all-or-nothing: there are no partial vectors, so a client retries only the failed batch. `usage.prompt_tokens` is the provider-reported count for that operation only.

Migrating to a new model: create a second profile pinned to the new space, re-embed the corpus into a shadow index, switch queries when it is complete, then retire the old profile. Switching the pin of an existing profile does not re-embed anything, so queries against an old index keep failing closed rather than silently mixing spaces.

Not yet covered by #31: token-count (rather than byte) limits, a console editor for the pin, per-item failure reporting inside one provider call.

## Reranking

`POST /v1/rerank` with `{"model": <profile>, "query": "...", "documents": ["..."], "top_k": 5}` returns `results: [{index, score}]`, best first. `index` always refers to the caller's original `documents` array, duplicates are kept as distinct entries, and ties keep the original order, so the output is deterministic for a given provider score list. Results carry no document text and the gateway stores nothing from the request: no corpus is retained or indexed, and the application remains responsible for retrieval, document permissions and citations.

Limits: 1 to `GW_RERANK_MAX_DOCS` (100) documents, each at most `GW_RERANK_MAX_DOC_BYTES` (32 KiB) and non-empty, `GW_RERANK_MAX_TOTAL_BYTES` (1 MiB) in total, query at most 8 KiB, `top_k` between 1 and the document count (`400` with `details.field` otherwise). Scores are provider-specific; do not compare them across models or profiles.

Supported targets: `openai` / `openai_compatible` accounts whose `config` declares `"supports_rerank": true`; the gateway calls `{base_url}/rerank` (Cohere/Jina-style `query`, `documents`, `top_n` in; `results[].index` and `relevance_score` out). Any other target is rejected with `400 unsupported_capability` before documents are sent. A provider result with an out-of-range or repeated index is rejected as `502 invalid_provider_response`. Profile policy, deadlines, budget reservation, idempotency and correlation apply; usage is recorded as kind `rerank`, unit `documents`, with cost unknown (not zero) because provider rerank pricing is not tracked.

Not covered by #34: capability discovery/preflight for rerank, per-document billing, rerank via Bifrost-managed model accounts, and a console control for `supports_rerank`.

## Optional media operations (accounts opt in)

These operations only run on `openai` / `openai_compatible` accounts whose `config` declares support; everything else fails with `400 unsupported_capability` (or a more specific code) before any content is sent.

| Operation | Account config | Notes |
| --- | --- | --- |
| `POST /v1/audio/translations` | `supports_translation`, `translation_targets` (default `["en"]`), `translation_sources` | Separate from transcription; request `language` and `target_language`; usage kind `audio_translation`. Translation cannot modify a transcript: the gateway holds none. Segment alignment is whatever the provider returns for `response_format=verbose_json`; the gateway does not normalise it. |
| `POST /v1/audio/speech` | `supports_speech`, `speech_voices`, `speech_formats` | Streams audio with the right content type, `no-store`, never touches disk, cancels upstream on disconnect, metered in input characters (upper bound after a disconnect). Not idempotency-wrapped so no audio is retained. Voice rights and "synthetic voice" disclosure are the consumer's responsibility. |
| `POST /v1/moderations` | `supports_moderation`, `moderation_taxonomy` | Returns the provider's category names plus `taxonomy_version`; unknown scores are `null`; any provider failure is `502 moderation_unavailable` with `classified:false`, never a clean result. Final user-facing actions stay in the consumer. Inputs are not logged. |
| `POST /v1/images/edits` | `supports_image_edit`, `supports_image_mask`, `image_edit_sizes` | Validates image count, type, size, mask format and mask/image dimensions before dispatch; never falls back to generation; usage kind `image_edit`. |

Usage rows are now written even if the client disconnects mid-request (they previously depended on the request context).

Not done: scoped input-file grants and expiring result files for image edits (inputs are uploaded inline), preflight/capability discovery for these operations, provider-specific price tables, and a console control for the account flags.

## Response caching (opt-in)

Default off. An administrator enables it per application with `response_cache_ttl_seconds` (0 = off, at most `GW_CACHE_MAX_TTL_SECONDS`, default 86400); setting 0 deletes stored responses. It applies to `/v1/chat/completions` only.

Eligible: non-streaming, no `tools`, deterministic (`temperature` explicitly 0, or the caller sends `X-Gateway-Cache-Nondeterministic: accept`), and the application keeps payloads (applications with `payload_retention_seconds` 0 are never cached). Only `200` responses are stored; failures, refusals, truncated or schema-invalid outputs are never cached, and a cancelled producer stores nothing.

Identity (SHA-256): application id, `X-Cache-Scope` (use it for per-tenant or per-user boundaries inside one application), `X-Cache-Context-Version` (bump it when the retrieved corpus or other context changes), a digest of the profile and all its targets (any profile change is a new revision), and the canonicalised request (messages, parameters, `response_format` and schema). Entries are per application, so another application can never read them, and authentication happens before lookup, so a revoked key gets nothing. Responses carry `X-Gateway-Cache: hit|miss`.

Accounting: a hit calls no provider and costs nothing. It is recorded as kind `cache_hit` with the avoided tokens as an estimate in `units` (unit `saved_tokens`); provider prompt-cache counters (`cached_read_tokens`) are untouched and are never incremented by a response-cache hit. Concurrent identical misses in one gateway process share a single execution; a waiter whose client leaves does not cancel the others, and if the leader fails each waiter runs its own attempt.

Bounds: `GW_CACHE_MAX_ENTRIES` (1000 per application, oldest evicted), `GW_CACHE_MAX_ENTRY_BYTES` (256 KiB). `DELETE /v1/cache[?profile=name]` purges the caller's entries.

Limits to know: single-flight is per process (replicas may each execute once); the corpus/permission boundary is whatever the caller puts in `X-Cache-Scope` and `X-Cache-Context-Version`, the gateway cannot see it; workspace-task reuse (the other half of #40) is not implemented.
