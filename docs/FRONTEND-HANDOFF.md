# Frontend handoff: per-profile usage

Backend is finished and merged. This document is the spec for the remaining console work; no
backend changes are needed.

## What exists now

`GET /admin/v1/usage/profiles` returns one row per profile for a time range. It is admin-token
authenticated like the other `/admin/v1` routes.

**Query parameters** (all optional):

| Param | Notes |
| --- | --- |
| `from` | RFC3339, inclusive. Default: 7 days ago |
| `to` | RFC3339, exclusive. Default: now |
| `application` | Application ID |
| `engine` | `codex`, `claude_code`, `agy`, `custom`, `openai`, `anthropic`, `gemini`, `ollama`, `openai_compatible` |

**Response**:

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

- Rows are ordered by request count, descending.
- `success_rate` is 0–1; durations are milliseconds; `cost_usd` is the recorded provider cost.
- Cached token counters are only non-zero for model-engine chat completions (subscription CLI
  tasks report no cache activity). Treat them as optional in the UI.
- An empty `profiles` array is a valid result.

**Drill-down**: the requests and summary endpoints now accept `profile`:

- `GET /admin/v1/requests?profile=rag-answer&from=...&to=...&limit=...&offset=...`
- `GET /admin/v1/usage?profile=rag-answer&from=...&to=...`
- Request details (`GET /admin/v1/requests/{id}`) include `usage.cached_read_tokens` and
  `usage.cached_write_tokens`.

## Work to do

1. **Types + client** in `web/src/api.ts`:

   ```ts
   export type ProfileUsage = {
     profile: string
     requests: number
     failures: number
     success_rate: number
     avg_duration_ms: number
     p50_duration_ms: number
     p95_duration_ms: number
     input_tokens: number
     output_tokens: number
     cached_read_tokens: number
     cached_write_tokens: number
     cost_usd: number
   }
   export type ProfileUsageResponse = {
     from: string
     to: string
     profiles: ProfileUsage[]
   }
   // add to createApi's returned object:
   profileUsage: (query = '', signal?: AbortSignal) =>
     request<ProfileUsageResponse>(admin(`/usage/profiles${query}`), { signal }),
   ```

2. **Usage tab** (`web/src/pages/activity/UsageSection.tsx`, rendered from
   `web/src/pages/ActivityPage.tsx`): add a **By profile** card below the existing chart.
   - Reuse the page's current `from`/`to`, application and engine filters; do not add new global
     controls.
   - Show a table with columns: Profile, Requests, Success, p50, p95, Tokens in/out, Cached
     read/write, Cost.
   - Format: `formatDuration` for p50/p95 (already exists), success as e.g. `97.5%`, tokens
     compact (`984k`), cost with `$` and two decimals (four for values under `$0.01`).
   - Each row gets a "View requests" action that switches to the Requests tab with the profile
     filter applied (the page already stores filters; add `profile` to its filter state and to
     the requests query string).
   - States: skeleton while loading, `ErrorCard` with retry, `EmptyState` when no requests match.
   - Query key: `['profile-usage', from, to, application, engine]`; refetch on the same live
     interval as the rest of the Usage tab if it polls.

3. **Requests tab**: add a visible "Profile" filter chip/select populated from the profile usage
   rows (or `GET /admin/v1/profiles`), and include `profile` in the requests query. This is what
   makes drill-down work.
   - Optionally show cached tokens as a column in the request table; details sheet already shows
     them.

4. **Tests/build**: `cd web && npm run typecheck && npm test && npm run build`. Add a Vitest test
   for the formatter if you add one; no Playwright change is required.

## Acceptance

- Usage tab shows one row per profile with the columns above, respecting the current range and
  application/engine filters.
- "View requests" lands on the Requests tab filtered to that profile and the same range.
- Empty and error states are handled; no layout overflow at 375/768/1024/1440 px.
- No backend or migration changes.

## Second handoff: profile policy and session workspaces

The backend also added two DSH-inspired fields that need console surfaces. Both are admin-only;
no app API changes beyond what is documented.

### Profile execution policy

`Profile` now returns `policy?: { sandbox?: string; allowed_tools?: string[] }`. Add to
`web/src/api.ts`:

```ts
export type AgentPolicy = { sandbox?: string; allowed_tools?: string[] }
// add to Profile: policy?: AgentPolicy
```

In `web/src/pages/profiles/ProfileEditorSheet.tsx`, add a **Policy** section to the editor:

- Sandbox: a Select with `Default`, `read-only`, `workspace-write`, `danger-full-access`
  (send `""`/omit for Default). Help text: "Codex sandbox inside the task container. The container
  is the isolation boundary; narrower modes may break agents that need to write."
- Allowed tools: a comma-separated TextInput for Claude Code tools, placeholder
  `Read, Glob, Grep`. Empty means the default. Help text warns that widening it gives the model
  more power inside the container.
- Send `policy: { sandbox, allowed_tools }` in the profile create/update payload. When the user
  did not touch the policy section, omit `policy` entirely: the backend preserves the stored
  policy on update. (Add a dirty flag so a save does not write defaults over a stored policy.)
- Validation: sandbox values above only; tool names 1–64 characters, at most 32, no duplicates;
  show the backend error from `invalid_profile` if it rejects.
- Show the policy in the profile card summary (e.g. `read-only · Read, Glob, Grep`).

### Session workspaces

`GET /admin/v1/sessions` rows now include `workspace`, `workspace_writable` and
`workspace_copy`. Add these to the `AdminSession` type and show them in the Sessions tab:
workspace path or "none", plus `read-only` / `write` / `copy`. Session creation itself is an
application API (`POST /v1/sessions`), not a console action, so no create form is needed.

## Third handoff: render tool and reasoning events

The task timeline now receives three additional SSE/event types. In `web/src/pages/TaskDetailPage.tsx`
(the timeline renderer), add cases:

- `tool_call`: show the tool name and a compact summary of `input` — `input.command` for Codex
  commands, `input.query` for web search, `input.file_path`/`input.tool` otherwise; a collapsible
  monospace JSON view for the full input.
- `tool_result`: show `output` in a monospace block; if `is_error` is true use the error style and
  show `exit_code` when present. `output` may be a string, array or object.
- `reasoning`: subdued/collapsed by default, with the `text` body.

Each payload is already capped at 4 KiB with a `(truncated)` suffix — render it as-is, don't assume
the full command output. Optionally group `tool_call`/`tool_result` sharing an `id` into one
expandable step. Keep the existing fallback for unknown event types.

## Fourth handoff: custom CLI engine

The backend now accepts accounts with `engine: "custom"`; the full config schema is in
[docs/CUSTOM-ENGINES.md](CUSTOM-ENGINES.md). Console work:

1. Add `custom` to the engine choices in `ConnectAccountSheet` (account creation). Auth choices
   are `none`, `api_key`, and `subscription` when the config contains `login_command`; the
   subscription path reuses the existing interactive login sheet, and `logout_command`/
   `health_command` make sign-out and Test connection meaningful. The config editor must be shown
   before starting a custom subscription login so `login_command` is present.
2. In the account config JSON editor, show a template/help for `command`, `input`, `output`,
   `text_path`, `session_id_path`, `resume_command`, `env`, `api_key_env`, `network` and
   `state_paths`; link to the doc. The existing JSON editor already stores arbitrary config.
3. Add `custom` to the profile target engine selector; the model field is a free-form label.
4. Add a `custom` label to `engineLabel` (e.g. "Custom CLI") and an icon if convenient.

No new API endpoints are needed.

## Fifth handoff: per-key rate limits

Keys now carry `rate_limit_per_minute` (default `0`, unlimited). Console work in
`web/src/pages/apps/AppKeysTab.tsx` and `web/src/api.ts`:

- Add `rate_limit_per_minute?: number` to the app key types (list and create responses).
- When issuing a key, show an optional number input "Requests per minute" (0 = unlimited,
  max 1,000,000) and send it in the create body.
- Show the limit on each active key (e.g. "60/min" or "unlimited"), with an edit action that
  calls `PATCH /admin/v1/keys/{id}` with `{"rate_limit_per_minute": N}` and refreshes the list.
- The 429 response for a key limit is `rate_limited` with
  `error.details.{limit,window,retry_after_seconds}`; display it like the existing app limit.
- Revoked keys keep their history; the limit is only meaningful for active keys.

## Sixth handoff: console log viewer

`GET /admin/v1/logs` is live. Add a **Logs** tab to System (alongside Services, Sessions, Settings,
Setup) with:

- `LogsResponse` types in `api.ts`: `id`, `at`, `level`, `service`, `message`, `attrs` (unknown).
- A table/list with time, level pill, service, message; expandable `attrs` JSON.
- Filters: service (`all`, `gateway`, `worker`), level (`all`, `debug`, `info`, `warn`, `error`),
  and a limit (default 200). Fetch once without `after` for the newest page.
- Prefer `GET /admin/v1/logs/stream?service=…&level=…` (SSE; `event: log`, `id`), resuming with
  `Last-Event-ID`; fall back to polling `after=<highest id>` if SSE is unavailable. Cap the client
  list (e.g. 1000) and pause rendering while the tab is hidden.
- States: empty ("No logs at this level"), error + retry, and a note that only warnings/errors are
  persisted by default (`GW_LOG_STREAM_LEVEL`).
- The System runtime-config card should also show `log_stream_level`, `log_retention` and
  `cli_dir` from `/admin/v1/system.config`.

## Seventh handoff: engine registry

`GET /admin/v1/engines` now returns the authoritative engine list (name, kind, display name,
description, capabilities, config schema). Replace hardcoded engine arrays in account creation,
profile target editors and `engineLabel` with this response:

- CLI agents (`kind: "agent"`): `agy`, `claude_code`, `codex`, `custom`.
- Model providers (`kind: "model"`): `anthropic`, `gemini`, `ollama`, `openai`, `openai_compatible`.
- `custom` carries a JSON Schema for its config; render a generic form from it in the account
  editor when present, and fall back to the JSON editor otherwise.
- Show `display_name` in selects and keep `name` as the stored value. Unknown engines returned by
  an older/newer backend should still be selectable if already stored on an account.

## Eighth handoff: interactive tasks and custom event maps

1. **TaskDetailPage**: when a `question` event arrives on a running task, show an input box and send
   `POST /v1/tasks/{id}/input` with `{"text": ...}`; render the `input` event as the answer.
   Disable the box when the task is no longer running; show the 409 messages (`not_interactive`,
   `task_not_running`).
2. **Timeline**: custom CLIs can emit the same `reasoning`, `tool_call`, `tool_result` events as
   built-ins through the account's `events` map; the existing renderers apply unchanged.
3. **Account editor**: expose `interactive`, `events`, `version_command`/`version_regex`,
   `login_command`/`logout_command`/`health_command` in the custom config form/help text.
4. **Account detail**: show the persisted `engine_version` for custom accounts (it comes from the
   version command on Test connection).
5. Task files are already available to custom CLIs at `/inputs`/`/workspace`; no UI change is
   needed beyond the existing file upload.

## Ninth handoff: media and provider headers

- Add image generation and transcription surfaces if useful: `POST /v1/images/generations`
  (JSON) and `POST /v1/audio/transcriptions` (multipart). Both use the selected profile's
  OpenAI-compatible account directly.
- Account editor: expose `extra_headers` for model accounts (JSON object), and show the CLI key
  variable (`OPENAI_API_KEY`/`ANTHROPIC_API_KEY`/`GEMINI_API_KEY`, or `config.api_key_env`).
- Settings/Playground can remain unchanged; media is API-only for now.

## Notes

- The console already has sessions, runtime configuration, budgets/alerts, webhooks, workspace
  permissions and advanced account config; do not rebuild those.
- If you want a cache-effectiveness column, compute `cached_read_tokens / (input_tokens +
  cached_read_tokens)` and label it "Cache reads" rather than a hit rate, since writes are not
  included.
