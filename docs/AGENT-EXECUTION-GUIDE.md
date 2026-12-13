# AI Gateway — generic agent execution guide

**Status — proposed implementation contract.** Written against `e057cac`. Only the baseline
section describes code verified in the repository; the API and lifecycle changes below are proposed
unless already present.

The gateway should be as simple as talking to Codex, Claude, DeepSeek or another model API:

```text
application prepares an authorized task
        ↓
gateway runs the model/agent with a provider account
        ↓
gateway returns an answer, structured result, artifact or error
```

Everything business-specific stays with the application that calls the gateway.

## 1. Boundary

| Calling application owns | AI gateway owns |
| --- | --- |
| Customer/tenant identity, permissions, PHI classification and masking | Authenticated task execution, provider selection, account fallback, concurrency and cooldown |
| Database access, query validation, query execution and evidence masking | Prompt/session transport, structured output validation, file transport and sandboxed execution |
| Case folder, conversation of record, business retention, approvals and replies | Short-lived task/workspace state, generic usage/cost reporting and task status |
| Source selection and release mapping | Mounting the exact read-only source reference supplied by the caller |
| Tool definitions, tool execution and write approvals | Returning model output/errors; it does not execute application tools |

The gateway must not own or learn:

- tenant selection or customer identification,
- PHI, support-data classification, masking or deletion policy,
- database credentials or query execution,
- case folders or long-term business records,
- customer-visible replies, fix approval or ticket closure,
- support-specific prompts or business rules.

The caller must not send raw PHI, database credentials, tenant secrets or other business-sensitive
content to the gateway. The gateway treats its input as opaque application data. It is not expected
to inspect, classify or mask support content.

A generic data-class or approval field in the gateway is defense in depth only, never the
authoritative permission model.

Business data access is outside the gateway. An application may use its own reviewed data broker or
database service; the gateway only receives the already-masked result when the application submits
the next task. The separate [data access broker proposal](specs/11-DATA-ACCESS-BROKER.md), where
present, is not a gateway dependency.

## 2. What “agent execution” means here

The gateway is an execution broker, not an autonomous business agent. It can:

- run a prompt against an approved profile/account,
- provide an optional read-only code workspace,
- accept uploaded files and return artifacts,
- enforce a structured output schema,
- return provider errors and usage,
- retry/fallback across compatible accounts when a task fails for an account-level reason.

It does not:

- decide what business data to read,
- hold a support database connection,
- run application tools or MCP servers in the first release,
- suspend for a business approval,
- retain a case workspace for 30 days,
- reconstruct a customer conversation from business evidence.

If an agent needs more data, the application can run the next task with that data. The gateway does
not need to know why.

## 3. Current baseline and gaps

Verify these against the implementation branch before coding.

| Area | Current behavior to reuse | Gap for reliable generic use |
| --- | --- | --- |
| Tasks | `POST /v1/tasks`, polling, cancellation, output schemas, file IDs, idempotency per application. | Durable task status after a worker/API restart and a documented reconnect/retry contract. |
| Sessions | Ordered turns and optional provider session continuation. | Portable context reconstruction when native provider state is unavailable. |
| Routing | Profiles, account order, health, cooldowns, fallback, usage/cost. | Effective capability/limit reporting and quota/reset visibility. |
| Workspace | Read-only source mount or disposable copied workspace; isolated runner. | Clear contract for exact revision, expiry and artifact collection. |
| Files | Upload/download and artifact storage. | Generic limits, provenance and expiry; no business case folder. |
| Console | Accounts, profiles, apps, activity, usage, task timeline. | Rate-limit/reset/fallback visibility and diagnostics. |

The existing application boundary remains: an app key identifies the application selected by the
caller, and the gateway must never expose another application's task, file or artifact.

## 4. Proposed API surface

Keep the existing task and session routes. Add only what is needed for reliable generic execution.

| Operation | Purpose |
| --- | --- |
| `GET /v1/profiles/{profile}/capabilities` | Return effective features/limits for the app and profile. |
| `POST /v1/tasks` | Submit a prompt with optional files, workspace, schema and profile. |
| `GET /v1/tasks/{id}` | Fetch status, result, usage and typed errors; safe to poll after a restart. |
| `GET /v1/tasks/{id}/events` | Resume a bounded event stream from a cursor. |
| `POST /v1/tasks/{id}/cancel` | Idempotent cancellation. |
| `POST /v1/sessions` | Create an optional ordered conversation. |
| `POST /v1/sessions/{id}/messages` | Append a turn using the same execution service as `POST /v1/tasks`. |
| `GET /v1/sessions/{id}` | Inspect ordered application-visible turns and context version. |
| Existing file/artifact routes | Upload inputs and retrieve outputs by ID. |

Do not add business toolsets, approval waits, case mounts, MCP management, a database broker or
business query endpoints to the first release.

### Request example

```json
{
  "profile": "deep-investigation",
  "input": {
    "instructions": "Analyze the supplied case and return the requested JSON.",
    "file_ids": ["file_case_attachment"],
    "workspace": "releases/medics/9.4",
    "workspace_revision": "0123456789abcdef0123456789abcdef01234567"
  },
  "output_schema": {
    "type": "object",
    "additionalProperties": false,
    "properties": {
      "summary": { "type": "string" },
      "nextAction": { "type": "string" }
    },
    "required": ["summary", "nextAction"]
  }
}
```

The application prepares instructions and masked context. The gateway does not know what a
“case”, “tenant”, “invoice” or PHI field means.

## 5. Task lifecycle

```text
queued -> running -> succeeded
                  -> failed
                  -> timed_out
                  -> cancelled
```

- Persist task input, status, attempts, result/error, usage and timestamps.
- Use an application-scoped idempotency key. Same key + same body returns the same task; same key +
  different body returns HTTP 409.
- A retry after an account/provider failure reuses the task and increments an attempt. It must not
  create a second logical task.
- A restart must not require the caller to resubmit accepted work. Task lookup and event replay are
  part of the public contract.
- Cancellation is terminal. Late provider output must not overwrite a cancelled/succeeded result.
- Do not add business `waiting_for_approval` or `waiting_for_tool` states in the gateway. The
  application owns those states and submits a new task when it has the answer.

## 6. Sessions

Sessions are optional ordering for a conversation. The application remains the authority for the
case/transcript.

- A session stores ordered application-visible turns, not hidden business evidence or raw PHI.
- The application supplies the authoritative summary and relevant references on each task.
- Provider-native continuation is an optimization. If it is unavailable, reconstruct from
  application-provided context and clearly report that the provider session was not reused.
- A session cannot outlive the application's retention decision; expiry and deletion remain the
  caller's responsibility, with gateway task/file retention as a separate generic policy.

## 7. Files and workspace

The gateway supports generic byte/file transport and can mount a read-only source reference.

- Inputs are immutable for the task, content-addressed and app-scoped.
- Validate type, size, count and extraction status; never execute uploaded programs or macros.
- Source is mounted read-only at the exact revision supplied by the caller. No silent branch
  substitution.
- A writable workspace, if used, is a disposable copy per attempt. It is not a persistent case
  folder and is never the authoritative record.
- Return a manifest with file ID, digest, size, media type, truncation and expiry.
- The application owns case files, query results, attachments, evidence retention and long-term
  storage.

Do not add `/case`, multi-mount business folders or a durable case workspace to the gateway.

## 8. Routing, rate limits and usage

Profiles are named routes over approved accounts. The existing router should remain the single
place that selects an account.

- Try targets in profile order; skip disabled, unhealthy, cooling-down or at-capacity accounts.
- Record every attempt, including failures and fallback.
- If an account reports a rate limit, record cooldown and reset information. Do not invent a reset
  time from prose.
- Expose current slots, health, configured fallback and known reset on the account/console.
- Report provider-reported usage and cost separately. Unknown cost is not zero.
- The application decides whether a business request may use another provider/account; the gateway
  may enforce a profile-level compatibility policy.

Provider-specific quota retrieval is adapter work: Codex exposes rate-limit windows through its app
server; Agy exposes `usage --json`; Claude/API providers may report only generic errors. Unsupported
providers must return “not exposed”, never a fabricated percentage.

## 9. Errors and recovery

Use typed errors that a caller can act on without matching English text.

```json
{
  "error_code": "rate_limited",
  "stage": "engine_execution",
  "message": "All compatible accounts are temporarily limited.",
  "retryable": true,
  "retry_after_seconds": 300,
  "request_id": "req_example"
}
```

Required distinctions:

- invalid input/schema vs provider failure,
- account auth/rate limit vs transient network failure,
- timeout vs cancellation,
- no eligible account vs provider error,
- successful empty result vs failed/refused request.

Recovery rules:

1. Deduplicate by task/idempotency key.
2. On restart, find the task and its latest attempt.
3. If the attempt is still running, reattach/poll; do not submit a duplicate.
4. If it completed, ingest the result once.
5. If it was lost, start a new attempt from the caller-provided task input.
6. Preserve the original failure when all fallbacks are exhausted.

The gateway may retain only short-lived execution state. The application owns durable business
context and checkpoints.

## 10. Security and isolation

- Authenticate every app request; scope tasks, files, sessions and artifacts to the app.
- Keep provider credentials and account state outside task workspaces and logs.
- Run agents with bounded CPU/memory/PIDs; keep the Docker socket out of the agent.
- Disable project-local config/MCP/hooks from untrusted source unless explicitly approved.
- Treat source, files and prompts as untrusted data.
- Mask/remove secrets before storing errors or events; do not log raw credentials.
- The gateway must not have production database credentials or direct network access to the
  support database.
- PHI masking/redaction is the caller's responsibility. The gateway may offer generic log
  redaction, but that is not a substitute for application-level masking.

## 11. Admin experience

Keep the existing Accounts, Profiles, Apps, Activity, Usage and System pages.

Minimum additions:

- account health, model count, allowed apps, concurrency slots,
- rate-limit/cooldown reason and exact reset,
- configured fallback account,
- task timeline with attempt/fallback/error,
- usage and cost by app/profile.

Do not add support-case screens to the gateway. Case views belong to Argus.

## 12. Implementation sequence

| Increment | Deliverable | Exit condition |
| --- | --- | --- |
| 0. Baseline | Inventory routes, migrations, runner, providers, console, tests; capture legacy requests. | Baseline reproducible. |
| 1. Durable task contract | Idempotency, restart/reconnect lookup, typed errors, event cursor, cancellation. | Duplicate/restart tests pass. |
| 2. Provider routing | Effective capabilities, fallback, cooldown/reset, usage/cost attribution. | Rate-limit/fallback tests pass without incompatible substitution. |
| 3. Sessions | Optional ordered turns and context reconstruction. | Restart with provider state removed resumes correctly. |
| 4. Files/workspace | Read-only source revision, file limits, artifacts, expiry. | Source bytes unchanged; cross-app isolation passes. |
| 5. Console | Rate-limit/reset/fallback and task diagnostics. | Operator can diagnose without DB edits. |
| 6. Qualification | Load, chaos, upgrade/rollback, live provider probes. | Acceptance matrix passes for declared scope. |

Unfinished capabilities stay disabled.

## 13. Acceptance tests

| ID | Scenario | Required proof |
| --- | --- | --- |
| A01 | Legacy compatibility | Existing tasks, sessions, files, cancellation, events and webhooks still work. |
| A02 | Idempotency | Duplicate submissions create one task; changed body with same key is 409. |
| A03 | Cross-app isolation | App A cannot read App B's task, file, artifact, event or session. |
| A04 | Restart recovery | Worker/API restart; caller reattaches to accepted task without duplicate output. |
| A05 | Provider fallback | Rate-limited account is cooled down and a compatible fallback runs the same logical task. |
| A06 | No fallback | Original error and known reset are preserved; no incompatible model substitution. |
| A07 | Structured output | Invalid schema is rejected before model spend; malformed output gets at most one repair and is never reported as success. |
| A08 | Session reconstruction | Native provider state removed; application-provided context produces the same visible next step. |
| A09 | Read-only source | Exact revision is mounted; source bytes/hash unchanged; project config cannot execute. |
| A10 | File lifecycle | Per-file/task limits, duplicate names, unsupported formats and artifact expiry are enforced. |
| A11 | Cancellation | Cancel during queue/run; exactly one terminal state; no late result overwrites it. |
| A12 | Timeout/rate limit | Typed errors, bounded retry, no retry storm, no fabricated quota reset. |
| A13 | No database credentials | Task input/env cannot reach the support DB; no DB secret is present in logs/artifacts. |
| A14 | Stale console tab | Old route chunk triggers one automatic reload, not an error screen or loop. |
| A15 | Load/rollback | Queue fairness, mixed-version compatibility and rollback evidence. |

Tests use synthetic data and fake providers. A real-provider smoke test is separate and authorized.

## 14. Release and rollback

1. Record baseline routes, schema, images, provider versions and current failures.
2. Apply additive migrations and keep old request handling.
3. Deploy compatible readers/workers before enabling new behavior.
4. Canary one app/profile; verify task recovery, fallback, files and console.
5. Promote gradually; watch error, latency, usage and cooldown signals.
6. Roll back images first; preserve expanded schema and accepted tasks.
7. Drain or recover active tasks before replacing workers.
8. Keep provider CLI versions pinned; qualify upgrades before advertising them.

Do not change live application permissions or business data as part of a gateway test.

## 15. Definition of done

- [ ] API/schema/docs describe only the generic task/session/file/workspace/routing contract.
- [ ] No business DB credentials, PHI policy, tenant mapping, case folder, approval tool or business
      retention is added to the gateway.
- [ ] A caller can submit, cancel, poll, restart, recover and retrieve an artifact using only public
      endpoints.
- [ ] Provider fallback and rate-limit/reset visibility are tested.
- [ ] Cross-app isolation and no-database-access tests pass.
- [ ] A runnable example uses synthetic data and the public API.
- [ ] Operator can diagnose a failed/rate-limited task from the console without database edits.
- [ ] Release notes list provider versions, feature switches, known limitations and rollback steps.

The standard is simple: the gateway executes a model task; the calling application owns the
business, the data policy and the customer conversation.
