# Argus integration plan

Status: investigation and plan. No changes were made to the Argus host.

Argus is a GitLab merge-request review service running on a separate host. It is an ideal
consumer of the gateway, but it should **not** be merged into it: Argus already has a clean,
provider-neutral execution seam, and the gateway should replace only the agent execution behind
that seam.

## What Argus is today

Argus is a TypeScript/Node service with PostgreSQL, a loopback API/console on `8787`, and a
GitLab webhook listener on `8788`. Its live architecture is:

```text
GitLab webhook/poller
        │
        ▼
 durable inbox ──► engine/workflows ──► evidence/Git checkout ──► agent backend
        ▲                                                              │
        │                                                              ▼
   PostgreSQL (jobs, leases, results, analytics) ◄── validation ◄── structured JSON
        │
        ▼
   outbox ──► GitLab notes / replies
```

| Layer | Responsibility |
| --- | --- |
| Sources | GitLab webhook + poller, signed events, dedupe, revision pinning |
| Engine/workflows | review, MR questions, commit questions, quality analysis, release notes, self-check, evolution |
| Evidence | exact-head Git snapshots, repo store, sanitization, diffs, citations |
| Agents | Codex, Claude, Agy, generic JSON CLI behind `ReviewBackendPort` |
| Validation | schema checks, finding validation, revision checks, merge gate |
| Destination | GitLab note upsert/reply, outbox and reconciliation |
| Console | Argus operator UI on `8787` |
| Evolution | builder/verifier agents creating and evaluating bounded patches |

The production Codex path is deliberately isolated: Argus runs read-only in a container, and the
Codex CLI runs on the host through a loopback SSH forced command with a bubblewrap sandbox. Argus
owns the per-job checkout under `/var/lib/medics-mr-review/workspaces`; the host CLI receives a
`cwd`, prompt on stdin, and a JSON schema, and returns structured JSON on stdout.

**The important seam** is `src/agents/adapters.ts`:

- `ExecutionBackend` / `ReviewBackendPort` has `name`, `capabilities`, `readiness`, and
  `review({cwd, prompt, signal, schemaPath, ...})`.
- `JsonCliBackend` already runs an arbitrary command with the prompt on stdin and parses JSON
  stdout.
- Capabilities include `structuredResult`, `cancellation`, and `readOnlyWorkspace`.
- Agent plans support `single`, `fallback`, `parallel`, `pipeline`, and `consensus`.
- The same adapters serve reviews, questions, quality analysis and evolution.

## Boundary: what stays and what moves

### Stays in Argus

- GitLab authentication, webhooks, polling, event dedupe, revision pinning.
- Job ledger, leases, retries, lanes, quiet periods, cancellation.
- Git snapshots, repository store, sanitization, diffs, evidence and citations.
- Review prompts, result schemas, finding validation, verdicts, scorecards.
- GitLab notes, outbox, reconciliation, console, analytics.
- Evolution policy, candidate generation, verification, CI/promotion gates.

### Moves to the gateway

- Account inventory and authentication (Codex/Claude subscription or API key).
- Account selection, concurrency, health, cooldown, fallback.
- Agent execution in the hardened per-task container.
- Per-app/per-key limits, budgets, usage, cost and logs.
- Provider abstraction for adding another CLI or model without changing Argus.

Argus becomes a **gateway application**: it uses an app key, a review profile, and the gateway's
task API. It never sees the gateway's account credentials; the gateway never sees Argus's GitLab
token or database.

## Integration contract

### Native `GatewayBackend` (preferred)

Add a backend implementing `ReviewBackendPort`:

```text
readiness():
  GET /healthz, /readyz
  optionally GET /v1/models with the app key to verify the profile is allowed

review({cwd, prompt, signal, schemaPath, reasoningEffort}):
  relative = path relative to GATEWAY_WORKSPACE_ROOT
  POST /v1/tasks
    { "profile": GATEWAY_PROFILE,
      "input": { "instructions": prompt,
                 "workspace": relative,
                 "workspace_write": false },
      "output_schema": <parsed schema JSON> }
  → 202 { id }
  poll GET /v1/tasks/{id} until terminal (or SSE if preferred)
  abort signal → DELETE /v1/tasks/{id}
  return result.structured (or parse result.text as JSON)
```

Key details:

- **Do not use `?wait=`**: the gateway caps synchronous waiting at 120 seconds; reviews can run
  for many minutes. Submit, poll or stream, and honor Argus's `MAX_REVIEW_MS` timeout.
- Send a stable `Idempotency-Key` derived from Argus job/revision/agent if the backend receives
  that identity; this makes retries safe.
- Map gateway errors:
  - `401/403` → authentication/authorization failure (do not retry on another account),
  - `429 rate_limited` → respect `Retry-After`, then let Argus retry,
  - `failed` with `error.type` `auth`/`rate_limited` → account fault; a gateway profile with
    fallback can retry,
  - `timed_out`/`cancelled` → map to Argus timeout/cancellation.
- Validate the returned object against Argus's existing validators. The gateway's
  `output_schema` enforces the provider shape, but Argus remains the authority on findings.
- Declare `capabilities()` as `structuredResult: true`, `cancellation: true`,
  `readOnlyWorkspace: true`; reject `allowCommands` until writable/evolution support is designed.
- Use one gateway profile per agent role (`argus-review-codex`, `argus-review-claude`,
  `argus-evolution-builder`, `argus-evolution-verifier`) so agent plans and cost attribution stay
  meaningful. A profile may itself have account fallback.

### Low-risk prototype: `json-cli` bridge

Argus already supports `REVIEW_BACKEND=json-cli` with a command that reads the prompt on stdin and
prints JSON. A small bridge script can call the gateway **without changing Argus core**:

```text
JSON_CLI_COMMAND=node
JSON_CLI_ARGS=["/opt/argus-gateway/gateway-bridge.js", "{schemaPath}", "{cwd}"]
```

The bridge reads stdin, submits to `/v1/tasks`, polls, and prints `result.structured`. It must
implement `--version` for Argus readiness. This proves routing, workspace access, schema handling,
timeouts and result quality before the native adapter lands. The native adapter is still preferred
for cancellation, readiness and error semantics.

## Workspace and permissions: the real deployment constraint

Argus's state root is private:

```text
/var/lib/medics-mr-review                 0700 medics-review:medics-review
/var/lib/medics-mr-review/workspaces      0700 medics-review:medics-review
```

Argus runs as UID/GID `997:973`; the gateway's task containers run as UID 1000. A direct bind mount
of Argus's workspace is therefore not readable by the gateway runner, and the gateway API process
also cannot validate the path.

Options:

| Option | How | Pros | Cons |
| --- | --- | --- | --- |
| **A. Read-only export (recommended pilot)** | Argus copies each job checkout into a gateway export root (`/var/lib/medics-mr-review/gateway-workspaces`) with `0755` directories and `0644` files; gateway mounts that root read-only | No UID changes, no access to Argus secrets, clean read-only boundary | One copy per review; disk/latency; cleanup |
| B. Matching identities | Run gateway `gw`/runner as `997:973` or grant ACLs | No copy; fastest | Couples UIDs; gateway account volumes are owned by 1000; runner hardening assumptions change |
| C. Shared filesystem | Co-locate or NFS a root readable by both | Scales across hosts | NFS permissions, latency, operational complexity |
| D. Upload archive as task input | Argus uploads a tarball to `/inputs` | No shared filesystem | Codex/Claude expect a real working tree; prompt paths break; large uploads |

For a first integration, **A** is the safest: the gateway worker (root in its container) can read
Argus's files, make the export, and the runner sees only the read-only export. Keep the Argus
state root private. Clean up the export after the task (or on a short retention) and never write to
the original checkout.

If gateway and Argus are on different hosts, the export root must be on shared storage visible at
the same path to the worker; otherwise reviews cannot use a real repository workspace.

## Deployment topology

Recommended pilot:

- Run the gateway stack on the Argus host (or a worker on the same Docker host), loopback-only:
  `GW_LISTEN=127.0.0.1:8080`, separate PostgreSQL, Docker socket only in `gw-worker`.
- `GW_WORKSPACE_ROOT=/var/lib/medics-mr-review/gateway-workspaces` (read-only in `gw` and
  `gw-worker`), `GW_WORKSPACE_RW_ROOT` unset for review profiles.
- Argus `GATEWAY_URL=http://127.0.0.1:8080`; app key in a protected file, not in the model
  environment allowlist.
- Gateway application `argus`, key with a per-minute limit, `max_inflight >=` Argus review
  concurrency (8), profile `argus-review` with Codex first and Claude as a fallback target.
- Gateway account(s) signed in independently; Argus no longer needs a host Codex login once the
  path is proven.
- Expose the gateway console only on loopback/VPN; Argus's console remains its operator surface.

This keeps the network and trust boundaries simple: Argus → loopback gateway; gateway → Docker
sandbox; GitLab credentials stay in Argus.

## Failure and lifecycle semantics

- **Argus lease/retry** remains authoritative for its job. Gateway task retries happen only through
  profile account fallback; Argus's `failed`/`superseded`/`cancelled` mapping stays as today.
- **Cancellation**: Argus aborts the backend signal; the adapter calls `DELETE /v1/tasks/{id}` and
  waits for the task to stop before returning. A cancelled Argus job must not later publish.
- **Timeout**: Argus `MAX_REVIEW_MS` remains the outer bound; the gateway profile timeout should be
  slightly larger, so Argus owns the user-visible timeout.
- **Revision changes**: Argus already rechecks the revision before publishing; gateway execution
  does not change that.
- **Gateway restart**: tasks are durable in PostgreSQL and the worker recovers; Argus polls the
  task and still applies its own revision/lease checks.
- **Usage**: record gateway task token usage in Argus's agent-run analytics when available; gateway
  request rows remain the cost/usage ledger.

## Phased rollout

1. **Baseline + export (1–2 days)**
   - Add a read-only export step and verify the gateway can mount and read a real Argus checkout.
   - Create the gateway app/key/profile on the Argus host.
2. **Bridge prototype (1–2 days)**
   - Configure Argus `REVIEW_BACKEND=json-cli` with the gateway bridge on one project.
   - Shadow mode: no GitLab publishing; compare structured results, latency, failures and usage.
3. **Native backend (3–5 days)**
   - Add `GatewayBackend` with config, readiness, cancellation, error mapping and schema handling.
   - Map agent roles to gateway profiles; keep the Codex host executor as a fallback.
4. **Limited production (1 week)**
   - Enable for one or two projects with publishing, then expand; monitor 429s, latency, schema
     failures, cost and review quality.
5. **Evolution and cleanup (2–3 weeks)**
   - Add writable/command support for evolution builder tasks if needed and legal under the
     existing sandbox policy; otherwise keep evolution on the host executor.
   - Remove the host SSH Codex dependency from Argus only after review parity and rollback are
     proven.

## Open decisions

1. Gateway on the Argus host vs a shared worker/NFS topology.
2. Export-copy vs matching UID/ACL for workspace access.
3. Which gateway profile/agent mapping is first (`codex` only, then Claude fallback).
4. Whether evolution remains on the host executor until writable workspace parity is proven.
5. Prompt sizes: the gateway task body is capped at 2 MiB; verify the largest review prompt and
   schema fit, or add a gateway file/input path for large prompts.
6. Whether Argus should record gateway cost/usage per agent run in its analytics.

## Non-goals

- Moving Argus's GitLab webhook engine, job ledger, evidence store, review prompts, validators,
  console or evolution policy into the gateway.
- Giving the gateway Argus's GitLab token or database.
- Having the gateway own repository checkout/evidence; Argus remains the evidence owner.
- Pooling subscriptions across unrelated users; accounts stay owner-scoped.
