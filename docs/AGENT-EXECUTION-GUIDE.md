# AI Gateway — implementation guide for reliable agent execution

**Status — proposed implementation and release contract.** Written against `d0cde6f`. Only the baseline section describes capabilities verified in the current source. The routes, settings, limits and examples that follow are proposed additions. Reconcile them with the actual branch before editing.

**Reading path** — Sections 1–3 set the boundary and lifecycle. Sections 4–9 define the contracts. Sections 10–11 cover operations. Sections 12–15 are the delivery checklist. Start with [the agent brief](AGENT-EXECUTION-HANDOFF.md) when assigning the work.

## 1. Assignment for the implementing agent

Deliver a backward-compatible service that lets an application give an agent a task, authorized files, persistent working storage, read-only references and a set of tools. The agent can ask for more evidence, wait for a person, resume later, recover after interruption and return a verified result. A business application must be able to adopt this through a documented public API without editing the gateway.

Implement the backend, migrations, runner isolation, provider adapters, app API, administration UI, client types, examples, tests, monitoring and operating procedures. Work in reviewable increments. Keep a checklist with commit, test command, observed result and remaining risks for each gate in section 15. A design, a green build or an emulator alone cannot close a gate. Do not declare support for a provider feature until the relevant adapter passes its conformance tests.

**First demonstration.** A client opens a conversation, attaches a screenshot and pinned source, asks for analysis, services two dependent tool requests, receives a draft and an artifact, then sends a follow-up after a restart. A second client cannot see any of it. Repeat with native session state removed and the first route unavailable. Reconstruct the conversation, preserve the working files and avoid repeating an already completed tool call.

**Business boundary**

| Calling application owns | Gateway owns |
|---|---|
| External events, customer identity, permissions to business data, conversation of record, business prompts and what constitutes a resolution | Authenticated execution, ordered turns, context delivery, provider selection, sandbox, workspace leases, tool transport and recovery |
| Source selection, release mapping, case folder, authoritative messages, long-term retention and human decisions | Checking the supplied revision, mounting authorized resources, short-lived execution state, replay checkpoints, policy enforcement and expiry of gateway copies |
| Query validation and execution, application credentials, publication, approvals and reconciliation of business changes | Tool schema validation, authenticated delivery, approval waits, duplicate suppression, receipts, bounded artifacts, usage and diagnostics |

Keep ticket systems, source control hosts, customer names, application SQL and domain-specific prompts outside the gateway. Do not add a database broker as a prerequisite. The [separate broker proposal](specs/11-DATA-ACCESS-BROKER.md) is optional. Business tools can live in the caller. No gateway feature should require direct access to a customer's production database.

## 2. Read before implementation

Start with [development](DEVELOPMENT.md), [application integration](APP-INTEGRATION.md), [HTTP API](API.md), [OpenAPI](../api/openapi.yaml), [runner](RUNNER.md), [security](SECURITY.md), [operations](OPERATIONS.md), [files](FILES.md), [reliability](RELIABILITY.md) and [existing specifications](specs/README.md). Check the implementation when a document describes a proposal. Record baseline failures before changing code.

| Area | Existing implementation to reuse | Gap to close |
|---|---|---|
| App requests | [Routes](../internal/api/server.go), [submission](../internal/api/tasks.go), [sessions](../internal/api/sessions.go). Tasks accept a profile, input, optional schema, file IDs and session ID. Idempotency is per application. | Add a durable turn contract, intent lookup and reconnect behavior independent of a transient worker. |
| Sessions | [Service](../internal/sessions/sessions.go), [store](../internal/store/session_store.go), [worker hooks](../internal/tasks/session_hooks.go). Existing sessions order work and can pin provider state. | [Explicit isolation modes](../internal/runner/isolation.go) currently reject sessions. Preserve that safety check for legacy requests. Add a separate portable mode with isolated attempts. |
| Storage | [Workspace resolution](../internal/runner/workspace.go), [access](../internal/workspace/access.go), [copies](../internal/runner/copy.go), [runner](../internal/runner/runner.go). Single workspace, disposable modes, file inputs and output artifacts exist. | Add multiple scoped references, immutable generations, persistent writes with conflict handling and recovery leases. |
| Interaction | [Task input](../internal/api/task_input.go) serves interactive custom tasks. Task events report progress. | Logging a tool event does not execute a caller tool. Add durable calls, results, approvals, suspensions and resumptions for supported engines. |
| Routing | [Capabilities](../internal/engines/capabilities.go), [router](../internal/router), [profiles](../internal/profiles), [admission](../internal/admission), [usage](../internal/usage). | Resolve capabilities as a combination, including model and CLI version, and carry limits across retries and waits. |
| Reliability | [Worker](../internal/tasks/worker.go), [leader](../internal/tasks/leader.go), [webhook ledger](../internal/webhooks/ledger.go), [retention](../internal/tasks/retention.go). | Fence stale workers, preserve successful side effects and original failures, and recover without losing inputs or duplicating outputs. |
| Console | [Existing pages](../web/src/pages), [generated types](../web/src/api/generated/schema.d.ts). | Extend current navigation, workflows, role checks and diagnostics. Keep existing deep links. |

**Protect existing clients.** Keep the old task, session, file, artifact, chat, embedding, image, audio, webhook, SSE and admin contracts working. Preserve old request hashes when new fields are absent. Existing clients may assume a closed list of statuses. Only opted-in durable clients receive new waiting states. Use a new API version if compatibility cannot be demonstrated. Never silently reinterpret a legacy writable workspace or session.

## 3. Design the durable execution model first

Use the existing Go service, PostgreSQL, queue, workers and Docker runner. Keep the web service free of a Docker socket. Prefer one implementation of admission, routing, execution and accounting for all entry points.

```mermaid
flowchart LR
  A[Application] -->|Submit or resume| API[App API]
  API --> DB[(PostgreSQL)]
  DB --> Q[Durable queue]
  Q --> W[Worker with lease]
  W --> R[Isolated engine attempt]
  R -->|Tool request| W
  W --> DB
  DB --> O[Delivery worker]
  O -->|Signed event or pull| A
  A -->|Tool result or decision| API
  W --> F[Scoped files and workspace generations]
  UI[Admin console] --> ADM[Admin API]
  ADM --> DB
```

Use these identities consistently across the API, event log, UI and metrics.

- **Application** owns the authorization boundary. Derive it from the API credential on every request.
- **Profile revision** records immutable execution settings. Snapshot it at admission. Recheck revocations, app permissions and emergency limits on every resume.
- **Session** orders a conversation. Its portable ledger can outlive any individual CLI process.
- **Turn** is one accepted application message with a monotonically increasing sequence. A turn owns one logical task. A question answered during a wait continues that turn.
- **Attempt** is one provider execution under a renewable worker lease. Multiple attempts can contribute to one task. Usage belongs to each attempt.
- **Workspace reference** grants a particular app access to one resource and generation. A mount is a per-attempt view of that reference.
- **Tool call** is a durable request with a stable ID, validated arguments, delivery history and terminal receipt.
- **Checkpoint** identifies committed messages, evidence references, completed calls, pending waits, usage totals and workspace versions sufficient for recovery.

### Storage and transaction boundaries

Inspect [migrations](../internal/store/migrations) and reuse existing tables where possible. At the baseline the last migration is 039. Allocate the next free numbers on the implementation branch. Suggested logical records follow. All child records must inherit application ownership through enforced keys or ownership-checked joins.

| Record | Required identity and invariants |
|---|---|
| Profile revisions and bindings | Unique profile plus revision, normalized immutable policy, allowed target set, toolset versions, policy hash |
| Sessions, messages and turns | Unique app plus external session key, unique session plus sequence, unique app plus client message ID within session, one active turn per session, version for optimistic concurrency |
| Tasks and attempts | Existing task ID, unique task plus attempt, owner, lease expiry, fencing generation, engine/model/version, account reference, stage, deadlines, sanitized failure, usage |
| Workspace references and leases | App, root ID, relative resource, generation, allowed access, source digest or revision, deletion state, active lease and write owner |
| Toolsets, calls and receipts | Versioned schemas, destination reference, side-effect class, unique task plus logical call ID, argument digest, expiry, result digest, optional file IDs |
| Waits, decisions and checkpoints | Unique wait ID, purpose, deadline, authorized actor, decision bound to exact operation digest, checkpoint version, context digest |
| Events, outbox and cleanup | Monotonic per-task cursor, durable event ID, delivery key, next retry, attempt count, terminal disposition and deletion tombstone |

Commit acceptance, idempotency record, turn sequence and queue entry atomically. Commit each state transition, checkpoint reference, event and outbound delivery intent together. Never hold a database transaction open across model execution, external HTTP or human waits. Use conditional updates with the current lease generation. Invalidate stale attempts before requeueing. Store large payloads outside hot rows and reference verified immutable blobs. Index owner lookups, active leases, due waits, pending callbacks and expiry scans.

### State machine

```text
queued -> running -> succeeded | failed | timed_out | cancelled
running -> waiting_for_tool | waiting_for_input | waiting_for_approval | paused
running -> retry_wait -> queued
waiting_* -> queued on valid response
paused -> queued on authorized resume
nonterminal -> cancelled or timed_out
```

- A waiting or paused task retains its session position, durable resources and deadline. Release GPU/model slots, provider concurrency and unnecessary containers. Track waiting quotas independently. Later user messages may queue without overtaking the current turn.
- Persist the pending call or question before notifying the application. Releasing a slot must not discard the only copy of context. A non-checkpointable adapter must declare that limitation and use the portable step protocol or reject the requested capability.
- Apply one terminal transition. Late results receive the same receipt for an identical accepted replay, otherwise a stable conflict or expiry error. Cancellation stops new work, interrupts the runner, revokes outstanding grants and records uncertain external effects for reconciliation.
- A pause is cooperative at a safe boundary. Report pause requested until a durable checkpoint exists. Never claim rollback of an action already performed externally.

## 4. Proposed public API

Use application keys on `/v1`. Admin configuration uses the existing authenticated `/admin/v1` role model. Never expose account secrets, host paths, provider session tokens or other apps' objects. Use 404 for out-of-scope IDs. The JSON below is a target contract for implementation.

| Operation | Contract |
|---|---|
| `GET /v1/profiles/{profile}/capabilities` | App-filtered features, limits, profile revision and supported combinations. Separate compatibility from current capacity. |
| `POST /v1/workspaces`, `GET /v1/workspaces/{id}`, `DELETE /v1/workspaces/{id}` | Register, inspect or revoke an authorized reference. Revocation never deletes an application-owned folder. |
| `POST /v1/sessions`, `GET /v1/sessions/{id}`, `DELETE /v1/sessions/{id}` | Extend existing operations with explicit portable mode, external ID, retention override and context version. |
| `POST /v1/sessions/{id}/messages` | Append a turn and create a task atomically. Return session ID, sequence, task ID and status. Use the same submission service as `POST /v1/tasks`. |
| `GET /v1/sessions/{id}/messages` | Cursor-paginated authorized messages and references. Exclude hidden reasoning and credentials. |
| `POST /v1/tasks` | Keep standalone tasks. Add opted-in durable execution with mounts, toolsets, limits and required capabilities. |
| `GET /v1/tasks/{id}`, `GET /v1/tasks/{id}/events` | Current snapshot and resumable event stream, including pending waits, usage, retry information and checkpoint version. |
| `POST /v1/tasks/{id}/pause`, `POST /v1/tasks/{id}/resume`, `DELETE /v1/tasks/{id}` | Idempotent lifecycle commands. Preserve existing cancellation semantics. |
| `GET /v1/tool-calls`, `GET /v1/tool-calls/{id}`, `POST /v1/tool-calls/{id}/result` | Pull outstanding calls, inspect a call and return success, failure or file-backed output. |
| `POST /v1/waits/{id}/response` | Answer a question or submit an authenticated approval or denial bound to its digest. Keep the old custom-engine input path unchanged. |
| Existing file and artifact routes | Upload, inspect, download, revoke and retrieve generated outputs. Reference files by ID rather than embedding large content in events. |

### Example interaction

An administrator authorizes two roots and a read-only toolset. The application registers each directory using a root ID and a validated relative path. A registration grant cannot exceed the root's policy. Example request bodies below use synthetic values.

```json
{
  "root_id": "app-data",
  "relative_path": "threads/42",
  "access": "read_write",
  "ownership": "application"
}
```

Create a portable session. A requested retention period may be shorter than the administrator's maximum. Reject excessive values with a clear error.

```json
{
  "profile": "deep-investigation",
  "mode": "portable",
  "external_id": "thread-42",
  "retention_days": 30
}
```

Submit the first message with a unique `Idempotency-Key`. The application may ask for stricter limits. Resolve them against operator policy.

```json
{
  "client_message_id": "message-001",
  "expected_context_version": 0,
  "input": {
    "instructions": "Investigate the discrepancy. Cite the evidence and save a draft.",
    "file_ids": ["file_screenshot"],
    "mounts": [
      {"workspace_id":"ws_thread","name":"case","access":"read_write","generation":7},
      {"workspace_id":"ws_release","name":"source","access":"read_only","revision":"0123456789abcdef0123456789abcdef01234567"},
      {"workspace_id":"ws_docs","name":"knowledge","access":"read_only","generation":2}
    ]
  },
  "toolsets": [{"id":"app-evidence","version":3}],
  "limits": {"active_seconds":1800,"max_tool_calls":30},
  "output_schema": {
    "type":"object",
    "additionalProperties":false,
    "properties":{"summary":{"type":"string"},"evidence_ids":{"type":"array","items":{"type":"string"}}},
    "required":["summary","evidence_ids"]
  }
}
```

Return HTTP 202 with a stable task ID. When a call is requested, emit a durable event containing a call ID. The authorized tool consumer retrieves the payload below.

```json
{
  "id":"call_01",
  "task_id":"task_01",
  "turn":1,
  "tool":"lookup_record",
  "toolset_version":3,
  "arguments":{"record_id":"example-42"},
  "effect":"read",
  "expires_at":"2030-01-01T10:15:00Z"
}
```

Post an idempotent result. A later call can refer to this evidence by ID.

```json
{
  "status":"succeeded",
  "result":{"row_count":2,"truncated":false},
  "file_ids":["file_result_csv"],
  "receipt_id":"application-receipt-01"
}
```

After completion, append a new message with the last acknowledged context version. If the provider session expired, rebuild context from the ledger. If the gateway session expired too, return a deterministic expiry response while a tombstone exists. The app can create a new session using its retained summary and authorized files.

### API guarantees

- Define idempotency scope, canonical request hash and retention for each mutation. Same key and same request returns the same identity. Same key with a different request returns HTTP 409. Normalize mount order only if order is semantically irrelevant. Include toolset versions, file IDs, revision, access, generation, schema and requested limits in the hash.
- Authenticate first. A replay of an accepted request must be discoverable even if the worker consumed its original inputs. Recheck current read authorization before returning metadata. Never recreate an expired task silently. Publish the deduplication window.
- Use 400 for malformed input, 401 for a missing or bad credential, 403 for an authenticated caller lacking an operation, 404 for unknown or inaccessible resources, 409 for stale state, 410 for owned expired resources with tombstones, 413 for payload limits, 422 for incompatible capabilities, 429 for capacity and 503 for temporary service outage. Preserve existing status codes on legacy paths.
- Preserve the current HTTP error envelope and stored task error fields. Add machine-readable stage, code, retryability, request ID, retry delay and absolute reset time when known. Emit `Retry-After` when meaningful. Do not fabricate reset times from ambiguous local clock text.
- Support cursor replay after a lost SSE connection. Sequence state before flushing readiness. If the cursor is outside retention, explicitly direct the caller to fetch a snapshot. Provide polling and signed webhook alternatives. Redelivery must not change business state.

### Reference client sequence

Build an executable example under `examples/` using this sequence and the generated contract. Use persistent client storage for the keys and cursors. The example should run unattended against a test deployment with a mock application tool server.

```text
register application-owned working folder and immutable revision
upload attachment, record returned file ID
create portable session, persist session ID and context version
persist the exact message request and its idempotency key
submit message, persist task ID
on transport interruption, retry with identical key and body
while task is nonterminal
    fetch state or resume events from last committed cursor
    if tool request belongs to this app
        look up previous receipt by call ID
        if absent, run permitted read and atomically record receipt
        send receipt using the same result key on redelivery
    if human decision required
        persist wait ID, return control to the caller
        resume after authenticated response
    if temporarily limited
        respect server delay and the original deadline
    persist processed event cursor
on success verify final schema and artifact digests
on failure report the typed reason, outstanding effects and recovery options
append follow-up after simulated restart using the new context version
revoke temporary grants, release session and check cleanup
```

In the example, the first read returns a randomly generated record key. The second read requires that key and produces a CSV containing a second random value. The final answer must match the second value. The follow-up must use a human correction introduced after the first answer. Assert these values, the number of tool executions, the unchanged source digest and the exact committed draft contents. This prevents a plausible canned response from passing the demonstration.

## 5. Workspaces and files

Extend the existing [workspace policy](specs/06-WORKSPACE-ACCESS.md). Keep single-workspace requests unchanged. Reject mixed legacy flags and multi-mount requests, duplicate names, overlapping targets, ambiguous aliases and unsupported access modes. Use server-assigned targets from a validated name, with reserved locations for runner internals. Reject arbitrary host paths. A directory existing on the caller's machine gives the runner no access unless the deployment has explicitly shared it.

| Location | Purpose and enforcement |
|---|---|
| `/case` | One persistent application workspace. Stage draft writes separately. Protect earlier evidence and originals with read-only views. |
| `/source` | Immutable source snapshot at the requested revision. No silent branch substitution. |
| `/knowledge` | Additional immutable reference generation. |
| `/inputs` | Scoped uploaded files, read-only, independent of source. |
| `/workspace` and `/scratch` | Clean per-attempt execution directory and bounded temporary space. |
| `/out` | Validated regular artifacts published after success. |

### Mount and commit procedure

1. Resolve references under app-specific authorized roots. Reject traversal, escaping links, special files, device nodes, unsafe hard links, protected system paths and writable aliases of read-only data. Resolve against stable handles or sealed staging directories to prevent validation-to-mount swaps. Check runner UID/GID access before admission and again before launch.
2. Pin the source generation and retain it through queueing, execution and recovery. A detached HEAD check alone does not authenticate file contents. Use an immutable snapshot or validated manifest of sanitized files. Exclude original Git objects and credential stores. Preserve provenance when redaction changes bytes. Make source-owner release explicit so a transient API failure cannot remove a live mount.
3. Start outside every untrusted tree. Keep the existing unprivileged Docker controls, resource limits, read-only root, restricted network and ephemeral credential state. Disable repository-defined agent configuration, hooks and automatic MCP discovery. Never persist provider login material in application files. Treat content as data even when it looks like instructions.
4. Acquire a fenced writer lease per app and resource. Multiple readers can share an immutable generation. Begin with one persistent writer per task. If multiple writable roots are later supported, define atomic commit semantics first. Order locks consistently.
5. Write to a private staging generation. Validate file types, names, counts, size, quota, hashes and authorized subdirectories before publishing. Compare the expected version, persist a manifest and promote through a recoverable commit protocol. Use atomic rename on the same filesystem or immutable blobs plus a conditional manifest update. Test a crash between storage promotion and database acknowledgement. Readers must see either the previous generation or the complete new one.
6. Discard uncommitted writes on failure, timeout or cancellation. After a successful checkpoint only explicit committed outputs survive. If another writer wins, return a version conflict and preserve the old generation. Never overwrite a newer generation during recovery.
7. Expire leases independently from business retention. For long waits, persist a durable snapshot reference and reacquire the mount before execution. If the app withdrew it, return a remount request or a typed failure. Do not silently substitute newer data.

### File pipeline

- Support images, text, CSV, PDF, spreadsheets, source, logs, archives and generated patches or scripts. Distinguish byte transport, native model input, local extraction and unsupported formats in capability responses. A file reaching disk does not prove the model can interpret it.
- Verify type and size, enforce per-file, task and app limits, normalize names, bound extracted bytes, file counts, nesting, pages, rows, pixels and processing time. Isolate parsers. Never execute macros, formulas, uploaded programs or embedded links during ingestion. Flag unreadable, encrypted or partially extracted content. Preserve originals separately.
- Reuse content-addressed storage with app-scoped metadata. Do not reveal another app's hashes or existence. A duplicate name must never replace an existing input. Permit result files only for the owning task and authorized recipient.
- Return a manifest containing file ID, name, media type, length, digest, provenance, expiry, truncation and extraction status. Give large outputs previews and downloadable IDs. Make incomplete output explicit and prevent failed attempts from appearing as successful artifacts.
- Keep file references pinned through in-flight work. Implement deletion for inputs, artifacts, transcripts, checkpoints, staged data, expired container volumes, callback payloads and logs. Define minimum audit metadata and independent backup expiry. Reference-count shared blobs. Test that deleting one reference does not remove another owner's bytes.

## 6. Portable conversation and context recovery

Support legacy native sessions and opt-in portable sessions. For portable sessions, run each attempt with isolated state. An adapter may use a compatible native continuation as an optimization only when the same authorized account, engine, session and policy permit it. Do not remove the current blanket guard on legacy session plus isolated mode until the new path is independently implemented and tested.

**Persist only what is needed to continue.** Keep ordered user messages, visible assistant responses, permitted tool requests and receipts, attachment IDs, source and workspace manifests, trusted app instructions by version, status, open questions, usage and approved summaries. Never store private model reasoning, provider credentials or a raw CLI home as conversation memory.

**Resume algorithm**

1. Authenticate, check ownership and status, deduplicate the message, verify the context version and reserve the next sequence.
2. Load the latest committed checkpoint and all later events. Revalidate current permissions and referenced resources. Identify outstanding operations before considering another model step.
3. If a tool outcome is uncertain, reconcile it. If a human decision is pending, remain suspended. Deliver already accepted results once in logical order.
4. Prefer compatible native continuation when safe. Otherwise start an isolated invocation with the authorized instructions, current summary, recent messages, relevant historical references, tool receipts and pending requests. Mark the continuation method in a visible event. Never transfer an old account's credential state to another route.
5. Bound context against the selected model's actual input and output budgets. Reserve capacity for results and the final answer. Summarize older visible messages with provenance and a covered-through cursor. Preserve human corrections, unresolved questions, approved decisions, identifiers and exact references. Keep the original ledger until expiry. Never silently omit mandatory context. Return `context_insufficient` if it cannot fit safely.
6. Commit the response, next checkpoint, artifacts, usage and turn closure exactly once at the logical level. Advance the queue only after the commit.

Keep a total active-runtime budget, elapsed deadline, maximum suspension interval, tool count, model turn count, output size, token budget and cost ceiling. Persist all counters. A retry, provider switch or new worker cannot reset them. Report which limit stopped progress and provide any safe partial result separately from a successful answer.

## 7. Application tools, callbacks and MCP

Build one durable tool protocol with two transports. The application can answer signed callbacks or pull pending calls. A gateway-managed MCP bridge can invoke operator-approved servers through the same authorization, quotas and receipts. Do not require an MCP installation for a caller that implements the HTTP protocol.

### Registration and policy

- Administrators register destinations, trust credentials, egress policy, app bindings and versioned tool definitions. Tool definitions include name, purpose, input and result schemas, effect class, deadline, size limit, concurrency, approval policy and retry semantics. Pin the definition hash for each accepted turn.
- Never let an uploaded project, model response or ordinary request supply executable server commands, callback URLs or secret environment variables. Allow only provisioned endpoints. Use scoped, short-lived credentials in the transport layer. Validate destination identity, redirects and network policy. Match the registered schema version before execution.
- Authorize each call against the current application, profile, session, tool, resource scope and policy. Verify structured arguments before delivery and validate results before adding them to context. Keep model-provided resource identifiers separate from trusted app authorization. The receiving application independently verifies business access.
- Start with read-only tools. Later allow explicit approval-gated effects. Bind the approval to app, call ID, canonical arguments, resource version, actor and expiry. Changed parameters invalidate approval. The model cannot approve its own request.

### Tool cycle

1. Normalize a provider tool request into the durable call record. A proposed tool is not an executed tool. Store the call before dispatch. Add a unique outbox entry and expose its status through polling.
2. Use a server-generated stable logical call ID across retries and a fresh delivery ID per transport attempt. Sign the timestamp, delivery ID and exact request bytes using a rotating key. Enforce freshness and replay protection. A delivery acknowledgement only confirms receipt. Keep the call pending until a validated result or terminal outcome arrives.
3. The application deduplicates by logical call ID and returns the original receipt after a duplicate. Accept a small structured result or scoped file IDs. Report partial results, skipped rows, redaction, unsupported input and failure explicitly. An empty successful query must remain distinguishable from a refusal.
4. Persist the receipt and its digest atomically with continuation scheduling. Repeated identical results return the previous acknowledgement. Conflicting results must be rejected and audited. Deliver the result with its provenance. Treat untrusted tool output as data.
5. Permit dependent calls and bounded independent reads. Preserve deterministic result order. Cap repeated identical calls without progress. Tools that change state run serially and require the configured authorization.
6. If the engine cannot natively suspend, use a validated intermediate response with a discriminant such as `request_tool`, `ask_user`, `request_approval` or `finish`. Checkpoint and launch a new isolated step after the result. Validate `finish` against the caller's final schema. Never parse arbitrary prose as an instruction to execute a tool.

**Delivery guarantee.** Callbacks can arrive more than once. If an external operation might have succeeded before its acknowledgement was lost, query its receipt or request human reconciliation. Never blindly replay a write, even after account fallback. Stop with `outcome_unknown` when the receiver cannot provide a definitive outcome. A tool without a safe reconciliation strategy cannot advertise automatic write retries.

### MCP adapter acceptance

Use an explicitly configured bridge outside the untrusted project. Verify current supported transports and authentication against the selected SDK and runner versions during implementation. Pin versions and test initialization, tool listing, cancellation, timeout, reconnect and schema changes. Filter the tool list per application. Reject unsupported protocol features clearly. A server changing its advertised permissions or schema cannot expand an active grant. A provider without native MCP can use the portable tool cycle when it meets the same contract.

## 8. Profiles, capabilities, capacity and cost

Extend the existing profile and router. Do not create a second account selector. Keep all defaults editable by authorized operators. Provide templates for quick analysis, deep investigation, code review, coding, document analysis and independent verification. Templates describe resources and execution behavior. The caller supplies business instructions.

Example proposed profile settings, intended as pilot values to tune after measurement:

```json
{
  "name":"deep-investigation",
  "execution_mode":"portable",
  "required_capabilities":["structuredOutput","isolatedMounts","portableSessions","applicationTools"],
  "limits":{
    "active_seconds":1800,
    "max_wait_seconds":86400,
    "max_tool_calls":30,
    "max_parallel_reads":3,
    "max_provider_attempts_per_step":3,
    "max_model_steps":20
  },
  "retention":{"session_days":30},
  "routing":{"fallback":"compatible_approved_targets","retry_transient":true}
}
```

- Extend [engine capabilities](specs/07-ENGINE-CAPABILITIES.md) and expose effective combinations of engine, CLI version, model, account, workspace policy, tool transport and profile. Distinguish native, gateway-emulated, unavailable and unverified features. Advertise supported file types, limits, reasoning settings and context sizes. A union of unrelated target flags is misleading. At least one route must satisfy every requested feature simultaneously.
- Filter by current app permissions, data restrictions, allowed region, compatible model and profile first. Apply capacity, cooldown, cost and health second. Reserve the chosen slot transactionally. Revalidate on every fallback. Never silently downgrade security, output requirements, tool access or release identity. Report the failed constraint without naming accounts to callers.
- Keep interactive work responsive under heavy background load. Enforce app and account limits, fair scheduling, bounded queue age and reserved capacity for higher-priority work. No busy retry loops. Release reservations on cancellation and wait. Cap queued, suspended and concurrent work independently.
- Attribute usage to app, profile revision, session, task and attempt, including failed attempts, tool loops and fallback. Preserve reported and estimated cost separately. Unknown cost is not zero. Prevent concurrent budget overspend through reservation and reconciliation. Test rate changes and missing provider usage.
- Display current capacity and known reset times in the existing accounts and profile screens. A healthy HTTP endpoint, a valid login, available quota and a compatible route are different facts. Provide a cheap authenticated preflight and an opt-in billable probe.

## 9. Failure and recovery contract

Use the provider error as the primary cause when fallback is exhausted. Record each route decision separately. Capture both output streams to completion, including structured errors emitted only on stdout. Redact before storing or displaying. Bound tails, mark truncation, and record stage, exit code, engine version, attempt and correlation ID. Keep sensitive raw prompts and credentials out of general logs, errors, traces and webhooks.

| Condition | Required behavior |
|---|---|
| Invalid schema, unsupported mount or missing capability | Refuse before charging for an AI turn. Report the field or incompatible requirement. Validate local schemas without remote fetches. |
| Missing source, changed revision, revoked access | Stop with a typed error. Release resources safely. Require an explicit replacement when the resource changed. |
| Short API interruption | Caller resumes polling the same task with backoff. Repeated submission must use the same idempotency key. A lost connection cannot invalidate the source lease. |
| Provider quota or account authentication failure | Cool down or mark the affected account unhealthy. Route only to compatible approved candidates. Preserve the original code and known reset information when none remain. |
| No capacity | Bound queueing by deadline. Expose a retry delay and queue reason. Never represent temporary capacity as a permanent business failure. |
| Network or transient provider fault | Retry with capped exponential backoff and jitter within the original budgets. Avoid multiplying retries across the client, gateway and SDK. |
| Malformed model result | Permit one bounded repair when configured. Validate again. Keep the final failure distinct from invalid caller schema. |
| Worker death, lease expiry or split ownership | A new worker fences the old generation, checks receipts, reuses committed context and requeues only recoverable work. A stale worker cannot publish. |
| Context or native session unavailable | Recover from portable history or return an explicit context error. Never restart as an unrelated conversation. |
| Tool refusal, timeout or uncertain write | Preserve the reason. Retry safe reads only. Reconcile uncertain effects before proceeding. |
| Disk full, corrupt blob, storage outage | Fail or pause before committing a partial generation. Keep the prior readable generation and alert the operator. |
| Cancellation during work or wait | Revoke new dispatches, stop execution, reconcile existing effects and retain a terminal record. |
| Gateway, database or deployment restart | Restore queues, leases, event cursors, pending waits and outbox deliveries. Do not require an app to resubmit accepted work. |

Example terminal error, with a synthetic delay supplied by the provider:

```json
{
  "status":"failed",
  "error":{
    "error_code":"rate_limited",
    "stage":"engine_execution",
    "message":"All compatible routes are temporarily limited.",
    "retryable":true,
    "retry_after_seconds":1800,
    "request_id":"req_example"
  }
}
```

Keep HTTP request errors and terminal task failures distinct. A client must be able to make retry decisions without matching English text.

## 10. Administration and operator experience

Extend the current console and generated client. Keep common tasks visible and advanced policy settings grouped. Every screen needs loading, empty, permission denied, stale, partial and error states. Polls must not reset filters, expanded rows, focus or draft changes. Support keyboard navigation, readable narrow layouts, accessible status text, deep links and browser back/forward behavior. Test the production build after an upgrade with a stale browser tab.

| Existing area | Operator questions and required actions |
|---|---|
| Home and System | Is the API ready? Are workers draining? Are tasks stuck or waiting? Show route capacity, oldest runnable task, waits by reason, failed callbacks, quota resets, storage pressure and links to filtered records. |
| Accounts and profiles | Which targets qualify and why was a route skipped? Show capability combinations, account health, cooldown, model/version, limits, cost and fallback order. Include a no-charge route preview and explicit live probe. |
| Applications | Which roots, tools, artifacts and profiles can this app use? Configure retention, quotas, scoped grants, key rotation, webhook destinations and callback verification. Show a permission preview before saving. |
| Activity and task detail | Show one chronological timeline for queue, attempts, tool calls, waits, retries, fallback, artifacts, completion and cleanup. Expose copyable request and task IDs, visible progress, failure reason and recovery options. Never expose hidden reasoning. |
| Sessions | Search by app and external ID. Inspect turn order, native versus reconstructed context, pending questions, active lease, limits, expiry and size. Allow authorized pause, resume, revoke and delete. |
| Workspaces and files | Show ownership, version, mount access, active leases, bytes, expiry and clean-up status. Distinguish revoke from delete. Warn before removing the last gateway-owned copy. |
| Tools and deliveries | Inspect versioned definitions, latency, approval and delivery history. Reconcile uncertain outcomes. Allow retry only when safe and audit the action. |
| Playground | Provide a synthetic example with two mounts, attachments, a read tool and follow-up. Show the equivalent public API requests with secrets omitted. |

Enforce permissions server-side as well as in the UI. Use the existing admin role and audit frameworks. Separate read-only metadata, sensitive content access, operation, grant changes and destructive actions. Record actor, target, prior and new policy digests, time, request ID and outcome. A caller's ability to run an agent never grants it administrative access.

## 11. Operations, security and retention

- Keep credentials in the existing secret infrastructure. Use separate credentials for provider login, user-facing app requests, callback signing and administrative access. Test rotation with active work and verify revoked grants cannot be reused.
- Preserve application isolation across API queries, storage, queues, provider state, tool dispatch, events, caches, exports and UI. Scope every lookup including event streams and artifact downloads. Eliminate cross-application data from error details.
- Run agents with bounded CPU, memory, PIDs, disk, execution time and network access. Provide a restricted execution profile for builds. Treat dependency installation and source-defined scripts as executable code. Require explicit policy for build execution and egress. Never mount the container runtime socket, host home or production credentials in an agent.
- Encrypt sensitive persisted content using deployment-approved storage controls. Keep payload visibility opt-in and audited. Redact logs and traces at ingestion. Exclude prompts, file contents, raw tool results, secrets and personal identifiers from metric labels. Limit captured error size.
- Make retention explicit per object class. Distinguish last meaningful activity from polling. Active leases and pending waits protect required inputs until expiration or revocation. At expiry revoke access, mark deletion, release references, reclaim unreferenced bytes, remove provider state where supported and record any remaining obligations. Surface external retention limitations. Never let a cleanup job follow a symlink or delete a business folder.
- Back up PostgreSQL, encryption material through the approved secret process, and referenced file generations consistently. Restore into an isolated environment. Demonstrate recovery of a pending wait and a completed turn without duplicate callback delivery. Document actual recovery time and recovery point.
- Use existing [observability](specs/01-OBSERVABILITY.md), [audit](specs/02-ADMIN-AUDIT.md), [usage](specs/05-USAGE-COST.md), [worker](specs/04-HA-WORKERS.md) and [delivery](specs/08-WEBHOOK-RELIABILITY.md) infrastructure. Review current behavior against those specs rather than duplicating tables or services.

### Required operational signals

Report p50, p95 and p99 for admission, queue delay, time to first progress, model execution, tool delivery and end-to-end completion. Separate human wait time from active work. Track success by engine and task type, fallbacks, cooldowns, retries, stalled leases, repeated tool calls, uncertain outcomes, rejected grants, file pressure, cleanup backlog, token use and estimated versus reported cost.

Provide alert thresholds configurable by deployment. Include a runbook for each actionable alert. At minimum cover all routes unavailable, old runnable work, repeated recovery, callback backlog, disk exhaustion, unexpected spend and elevated error rate. Distinguish scheduled maintenance and expected idle waits. Expose liveness, readiness, dependency health and usable execution capacity separately.

## 12. Implementation sequence

Execute in order unless independently testable work can proceed safely. Each increment must ship its schema, implementation, tests, documentation and applicable operator controls together. Keep unfinished capabilities disabled. Default feature switches below are proposed names.

| Increment | Deliverables | Exit condition |
|---|---|---|
| 0. Baseline | Inventory existing endpoints, profiles, engine versions, UI routes and retention jobs. Capture representative legacy requests and responses with synthetic data. Record current test failures and latency. | Baseline reproducible from a clean checkout. |
| 1. Contract and durable lifecycle | OpenAPI, generated types, application grants, capability preflight, errors, idempotency, migrations, durable task flags, sequencing, leases and outbox. | Duplicate submissions, stale workers and mixed versions pass integration tests. |
| 2. Workspaces and files | `multi_mounts`, root grants, staged generations, source pinning, read-only mounts, manifests, extraction and cleanup. | Read source, edit draft, reconnect and recover committed files. Cross-app and stale-generation tests pass. |
| 3. Sessions | `portable_sessions`, ordered turns, state reconstruction, context limits, pause, inputs, expiry and cancellation. | Resume on a different compatible account after native state is removed. |
| 4. Tools | `application_tools`, call records, signed delivery and pull, receipts, approvals, result files, step protocol and `managed_mcp`. | Two dependent tool calls complete, and a crash after external commit cannot cause a second effect. |
| 5. Profiles and routing | Combined capability matching, limits, queue fairness, compatible fallback, telemetry and cost reconciliation. | No incompatible downgrade or budget reset under failures. |
| 6. Operator and client experience | Finish admin screens, role matrix, playback of visible events, generated client, examples and runbooks. | Operator diagnoses and recovers seeded failures without database edits. |
| 7. Qualification | Engine conformance, real probes, load and chaos tests, upgrade and restore rehearsal, canary, verified rollback and release evidence. | All mandatory gates below pass for the declared release scope. |

## 13. Required tests

Use deterministic fake providers in CI. Extend [fake CLI](../test/fakecli), [fake login](../test/fakelogin), [mock provider](../test/mockprovider), [reliability](../test/reliability) and [load](../test/load) fixtures. Add a fake application, signed callback receiver, mock MCP server and controllable clock. Use synthetic data. Inject faults at transaction boundaries with synchronization barriers instead of relying on sleeps. Inspect persisted state, actual bytes, callbacks, usage and running containers after each scenario.

| ID | Scenario | Required proof |
|---|---|---|
| A01 | Legacy client replay | Old tasks, chat, sessions, files, cancellation, events and webhooks work against the upgraded service. Original idempotency hashes resolve. |
| A02 | Duplicate and conflicting submission | Concurrent identical submissions and lost acknowledgements produce one task and turn. Changed payload with the same key returns 409. |
| A03 | Concurrent messages | At least 20 messages to one session yield a deterministic sequence. No overlapping writers or missing turns. Other sessions progress. |
| A04 | Multiple mounts | Agent reads a random source nonce, writes a case draft, reads reference docs, returns an artifact. Original source bytes and metadata remain unchanged. |
| A05 | Access boundaries | Two apps with the same external ID cannot cross-read sessions, mounts, evidence, files, tools, logs or events. Revocation takes effect during a wait. |
| A06 | Untrusted inputs | Invalid project config, unsafe links, special files, overlapping targets and archive expansion are rejected or isolated. No project-local tool starts. |
| A07 | Commit recovery | Kill the worker before and after storage promotion, then after DB commit. No partial generation, duplicate artifact, lost prior version or orphaned writable mount. |
| A08 | Worker and API restart | Stop the active worker and API mid-task. Reconnect using the original task ID and event cursor. The source still exists and the stale worker cannot finalize. |
| A09 | Session reconstruction | Remove native state. Restart, switch compatible account and ask a question requiring a prior human correction and file. Correct result and recorded recovery mode. |
| A10 | Context compaction | Exceed the context budget. Preserve decisions, exact references and unresolved questions. Oversized mandatory context fails explicitly. |
| A11 | Dependent tool calls | Second read uses a value available only from the first. Test direct results and CSV-backed results under both transports. |
| A12 | Approval and human wait | No provider slot is held while waiting. Denied, expired, duplicated or changed approvals cannot trigger an action. A valid answer continues the correct turn. |
| A13 | Lost tool acknowledgement | Simulate external commit followed by link loss. Reconcile by receipt. Count exactly one external effect or an explicit unresolved stop. |
| A14 | Delivery faults | Duplicate, stale, reordered, malformed and unauthorized deliveries cannot corrupt context. Dead-letter and replay work under role checks. |
| A15 | Provider failure | Simulate 429, expired auth, unavailable model, missing CLI, truncated stdout, structured stdout-only errors and timeouts. Verify route choices, redaction and bounded retry. |
| A16 | No remaining route | Preserve the original error code, safe message and known retry information. Assert no retry storm and no incompatible model substitution. |
| A17 | Malformed output | Invalid input schema consumes zero model turns. Invalid response receives at most the configured repair allowance. A failed repair never appears successful. |
| A18 | File lifecycle | Verify duplicate names, aggregate limits, unsupported formats, partial extraction, shared blobs, permission revocation, artifact provenance and expiry during active work. |
| A19 | Cancellation races | Cancel during queueing, execution, tool wait, retry and completion. Exactly one terminal result, no stale publication, no leaked slot. |
| A20 | Resource and cost limits | Simulate disk full, memory limit, large output and concurrent budget reservations. Fail safely and reconcile all attempts. |
| A21 | Cleanup and restore | Fast-forward retention, reopen during cleanup, restore from backup and repeat deletion. No active resource is lost and external application folders remain intact. |
| A22 | Upgrade and rollback | Mixed old/new workers, migration rerun, binary rollback and re-upgrade preserve legacy traffic and parked durable work. |
| A23 | Console | Verify roles, mobile and desktop layouts, keyboard use, task timeline, failure diagnosis, filters, deep links, stale tabs and retry safeguards in a real browser. |
| A24 | Load and fairness | Run the [load scenarios](specs/09-LOAD-CHAOS.md), including 20 apps × 10 tasks, slow jobs, callback storm and DB restart. Publish percentiles, queue fairness, failures and resource deltas. |
| A25 | Provider conformance | For each advertised engine/version, execute the common contract suite and an approved real-provider smoke test. Unsupported combinations fail at preflight. |

### Commands and evidence

Use a clean, disposable test environment with Docker, Compose v2, PostgreSQL test containers and the toolchain specified in [development](DEVELOPMENT.md). Confirm script behavior and prerequisites on the actual branch. Do not point restart, cleanup or chaos scripts at a live deployment.

```sh
git status --short --branch
git rev-parse HEAD
go version
node --version
docker version
docker compose version
(cd web && npm ci)
# After intentional OpenAPI changes, regenerate and review the committed diff.
(cd web && npm run api:generate)
./scripts/openapi-check.sh
./scripts/check.sh
go test -race -count=1 ./internal/...
(cd web && npm run test:e2e)
./scripts/reliability.sh
./scripts/load.sh
GW_LOAD_MODE=full GW_LOAD_WEBHOOK_EVENTS=10000 GW_LOAD_COMPOSE=1 ./scripts/load.sh
git diff --check
```

Install Chromium with `cd web && npx playwright install chromium` if needed. The current [Playwright config](../web/playwright.config.ts) starts Vite on port 4173. Use an isolated backend for tests that need live data and run an additional production-build browser smoke test. Record skipped tests, missing prerequisites and flaky reruns. A skipped Docker test needs a successful run with Docker before release. Add the new scenarios to CI and document their exact commands. Run longer tests on a dedicated schedule and before promotion. Do not weaken existing suites to obtain green status.

For a separately authorized live probe, use [the isolated smoke script](../scripts/isolated-smoke.mjs) with `GATEWAY_URL`, `GATEWAY_APP_KEY_FILE`, `GATEWAY_PROFILE` and `GATEWAY_WORKSPACE_ROOT` set in the client environment. It consumes model quota. Extend it with a synthetic portable conversation, multiple mounts, two dependent reads, a file result, one follow-up, context recovery and cleanup. Test provider failover deterministically with fakes. Never deliberately exhaust a real account.

## 14. Release, rollback and maintenance

1. **Baseline and capacity.** Record current active work, schema, release and image digests, storage, quota, configured roots, model versions and representative latency. Set explicit pass thresholds before running load tests. Require zero cross-app disclosures, duplicate externally committed effects, lost acknowledged turns, source mutations and unreconciled active leases.
2. **Expand safely.** Back up first. Apply additive migrations with bounded backfills. Keep old columns and old request handling. Ensure old workers cannot claim new job types or interpret new states. Add worker capability heartbeats and dedicated queue routing if needed.
3. **Deploy dark.** Deploy compatible readers and workers before admitting new requests. Keep switches off by default. Verify legacy clients, login, quotas, file permissions, readiness and SSE.
4. **Canary.** Enable one synthetic app and a compatible profile. Test the complete demo and inspect the stored results, usage and cleanup. Then enable a low-volume approved app. Pause expansion on unexplained errors, missing audit data, cost spikes, stuck waits or stale grants.
5. **Promote.** Roll out per app and feature. Drain workers rather than replacing active tasks abruptly. Verify deployed revisions and image digests, actual readiness, live API responses, browser UI and post-release error and latency trends. Preserve unrelated deployment overrides.
6. **Roll back.** Disable new admissions first. Drain or checkpoint active runs. Keep a compatible worker available for parked jobs. Revert the binary and UI to recorded images only when compatible with expanded schema. Preserve receipts, leases, audit and artifacts. Verify old clients and recovery before reopening traffic. Delay destructive schema contraction to a later release.
7. **Maintain.** Pin engine images and CLI versions. Run capability probes before advertising a new version. Test one adapter at a time, record compatibility and keep the prior image for rollback. CLI upgrades, credentials, patches and capacity remain ongoing operational responsibilities.

Implementation authorization is separate from production release authorization. The implementing agent should open reviewable changes and provide a release plan. Deploy only to environments the operator has authorized. Never publish live credentials, host addresses or business data in examples or evidence.

## 15. Definition of done and handoff

Return an evidence table with columns **Gate, commit, environment, test IDs, result, evidence link, remaining risk**. Use Pass, Fail, Blocked or Not run. Document every exclusion. Keep implementation status and deployment status separate.

- [ ] Contract and compatibility — A01–A03, versioned OpenAPI, generated types and working client examples.
- [ ] Storage and isolation — A04–A07, A18 and A21, including real read/write proof and cleanup.
- [ ] Continuity and interaction — A08–A14, including portable recovery and both HTTP and MCP transport.
- [ ] Provider reliability — A15–A17, A19, A20 and A25, with a per-engine support matrix.
- [ ] Operations and UI — A22–A24, role checks, dashboards, alerts, load results, backup restore and rollback evidence.
- [ ] A reference application outside the gateway core uses only the public API to open a session, attach files, serve tools, resume after restart and retrieve outputs. Include a runnable client and a plain-language integration guide.
- [ ] An authorized operator can diagnose a quota stop, workspace failure and uncertain tool outcome without direct database edits.
- [ ] The handoff lists merged revisions, deployed revisions where authorized, feature switches, known limitations, provider dependencies, documented retention and exact rollback steps.

The practical standard is that a new business application can integrate through configuration, public endpoints and its own tools. Any requirement to add a customer-specific branch to the gateway is a reason to revisit the boundary.
