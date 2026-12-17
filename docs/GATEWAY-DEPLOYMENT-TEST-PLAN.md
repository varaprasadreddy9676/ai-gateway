# Gateway release test plan before Argus integration

**Staging integration gate — PASS for synthetic POC work. Full production qualification — BLOCKED.**
Gateway `d4296a68f4070d40f47b86892dd120fc87ea8a16` is deployed on staging. API, worker,
PostgreSQL and `/readyz` are healthy; the host egress guard is active. Post-deploy synthetic
checks through the Argus caller verified structured tasks, concurrent idempotency, file
round-trip, session continuation, cross-application isolation, an isolated read-only workspace,
and private-network egress denial. The cleanup fix is present and no file-cleanup warnings
appeared during the post-deploy observation interval. This is sufficient to begin Argus
implementation and synthetic staging rehearsal against this gateway.

This does not qualify the gateway for customer-case processing or a production release. The
complete A01–A15 matrix, provider fault tests, file expiry/limit/artifact checks, API/worker
restart recovery on this deployment, stale-asset recovery, operator journeys, rollback and
final usage reconciliation remain incomplete. Keep support email disabled and use synthetic
cases until the relevant Argus workflows are implemented and reviewed. Do not send customer
support cases as part of gateway qualification. See the [run sheet](GATEWAY-TEST-RESULTS.csv),
[A01–A15 specification](AGENT-EXECUTION-GUIDE.md), [API](API.md),
[OpenAPI](../api/openapi.yaml), and [operations](OPERATIONS.md). The previous release was
`ab71a41`; the pre-deploy database and Argus overlay backups are recorded in the run sheet.

## 1. Decision and scope

### Current staging candidate

The gateway repository on staging is at `d4296a6`. Compose reports the API healthy, worker
running, and PostgreSQL healthy. `/readyz` reports both database and worker healthy. The
host's `ai-gateway-agent-egress.service` is active and the guard reports `gw-agents-br`.
A disposable agent runner reached public HTTPS (`api.github.com`, HTTP 200) while connections
to the gateway host address and the gateway API on a separate Docker bridge timed out. The
staging queue was empty after tests.

A live task through the Argus consumer returned schema-validated `{ "total": 42 }`. Two
identical concurrent submissions returned the same task ID and one attempt; conflicting
reuse of the idempotency key returned `409`. A synthetic 48-byte file round-tripped exactly.
A two-turn session recalled its marker. A temporary second application received `404` for
Argus task, event, artifact, session and file reads/mutations; a foreign file reference was
rejected with `400`, while the owner kept access. The temporary application and test resources
were removed. Invalid structured output schema returned `400` before a task was created.

The isolated read-only workspace probe read the fixture nonce while the fixture contained a
`.codex/config.toml` requesting an invalid model, and verified the source file was unchanged.
No worker file-cleanup `ENOENT` warnings appeared during the post-deploy observation interval.
The authenticated system endpoint returned fresh API and worker heartbeats, one online worker,
zero stale workers, and an empty queue. The open browser console had an expired admin session
and showed cached heartbeat values; its refresh action correctly required reauthentication.
The authenticated API confirmed those cached values were stale UI data, not a live heartbeat
failure.

### Qualification boundary

The following remain open before real customer-case data or production use: previous-client
compatibility and webhook delivery, lost-response/restart idempotency, live API/worker restart
recovery, live provider cooldown/fallback behavior, repair/persistent schema rejection, session
reconstruction and concurrency, file retention/limits/artifact expiry, live cancellation, the
full provider-error matrix, egress canary and reboot persistence, stale-asset recovery, full
operator and consumer journeys, rollback, and final usage reconciliation. Local fake-provider
load/reliability tests cover many failure paths but do not substitute for these live checks.

### Latest pre-deploy checkpoint — 2026-12-14 02:49 UTC

Before deployment, staging was confirmed at `ab71a41`, with no queued/running tasks. A protected
9.7 MB PostgreSQL backup and a mode-0600 copy of the Argus Compose overlay were saved under
`/home/sai/backups/`. The untracked `deploy/compose/argus.yaml` overlay and PostgreSQL volume
were preserved during deployment.

### File-cleanup finding and retest

Three cleanup warnings had been observed on the prior build. The race fix was merged as
`289f587` in [PR #10](https://github.com/varaprasadreddy9676/ai-gateway/pull/10), and the
race-enabled local regression test passed. The fix is now deployed as part of `d4296a6`.
The 48-byte file round-trip and a post-deploy observation interval passed with no cleanup
warnings. File expiry, storage limits and artifact expiry still require tests.

Release owner identifies the immutable candidate and previous good release. A tester acts as
an application through public APIs. An operator controls staging faults and observes the
console. An independent reviewer checks evidence and signs the decision.

**Argus implementation may proceed using synthetic fixtures on this staging gateway.** Keep
real support-case data, customer replies, Bugzilla writes, and production rollout behind the
remaining qualification gates. Use PASS, FAIL, BLOCKED or NOT RUN. Record partial coverage in
notes; a simulated pass cannot replace a required live pass. Never exhaust a real subscription
to provoke throttling.

Stop immediately for cross-application disclosure, unexpected external writes, an exposed
secret, source mutation, unbounded retries or breach of the approved spend ceiling. Pause
submissions, notify the operator, reconcile accepted tasks and preserve sanitized evidence.
Retest the fix and affected gates on the new build. Do not carry forward a green result across
unverified builds.

## 2. Prepare the release and fixtures

1. Record UTC run ID, operator, deployment URL, client network path, API and worker image
   digests, Git SHA, console build, schema migration level, CLI versions, feature switches,
   profile limits and previous release digests. Verify running instances against the release
   manifest before and after tests. Include the actual reverse proxy and TLS path.
2. Use dedicated staging for restarts, controlled outages, expiry changes, rollback and load.
   Use a disposable equivalent environment pinned to the same images for disruptive checks
   if staging is shared. Record parity and differences. Never fault a shared production service.
3. Create test applications A and B with distinct keys, allowlists and storage. Prepare
   operator and read-only console users, an approved primary and compatible fallback,
   a primary-only profile, a controlled provider fixture and an isolated webhook receiver.
   Keep keys in protected files. Record aliases only. Use no customer data or support DB.
4. Approve ceilings for elapsed time, concurrency, requests, tokens, cost and disk. Record
   configured timeouts, retry caps, recovery target, cooldown window, expected throughput,
   p95 latency and queue wait targets before running. Missing limits block load testing.
5. Generate per-run random markers for A, B, files, two source commits and the consumer
   rehearsal. Keep expected answers in the test harness outside prompts. Prepare small text,
   CSV, same-name files with different hashes, unsupported input, and fixtures just below,
   at and above documented per-file and aggregate limits. Use a short test-only expiry.
6. Prepare a small two-commit repository with different marker values at the same path and
   a harmless project-local config that would select an invalid model. Include a benign
   configuration activation sentinel in an isolated runner fixture. Prepare an approved
   sanitized medics checkout pinned to a known commit for the scale test. If unavailable,
   record a size-matched substitute separately and mark actual checkout coverage blocked.
7. Copy the run sheet outside the repository. Duplicate rows per provider, fault and browser.
   Save UTC timestamps, request/task IDs, redacted HTTP status and error codes, event sequence,
   attempt counts, file digests, screenshots, usage and operator evidence. Never store bearer
   headers, cookies, raw environment dumps, unredacted HAR files or source contents in reports.

## 3. Preflight and first live task

Run from the intended caller network. Set the base URL without a trailing slash, a disposable
application key file and a profile authorized for a small live task. Use HTTPS for remote
keys. Keep shell tracing off. The following Bash example requires curl and jq. It submits
one billable request. Run only after confirming the target, limits and release contract.

```bash
set -euo pipefail
set +x
umask 077
: "${GATEWAY_URL:?}" "${GATEWAY_APP_KEY_FILE:?}" "${GATEWAY_PROFILE:?}"
run=$(mktemp -d)
echo "Private evidence directory $run"
curl -fsS --max-time 10 "$GATEWAY_URL/healthz" | jq -e '.status=="ok"'
curl -fsS --max-time 10 "$GATEWAY_URL/readyz" | tee "$run/ready.json" |
  jq -e '.status=="ok" and .checks.database=="ok" and .checks.worker=="ok"'
api() {
  printf 'Authorization: Bearer %s\n' "$(cat "$GATEWAY_APP_KEY_FILE")" |
    curl -fsS --max-time 30 -H @- "$@"
}
api "$GATEWAY_URL/v1/models" > "$run/models.json"
key="qa-$(openssl rand -hex 16)"
printf '%s\n' "$key" > "$run/idempotency"
jq -n --arg p "$GATEWAY_PROFILE" '{
  profile:$p,input:{workspace_mode:"none",instructions:"Return 19 plus 23 in total."},
  output_schema:{type:"object",additionalProperties:false,required:["total"],
    properties:{total:{type:"integer"}}}
}' > "$run/body.json"
api -H "Idempotency-Key: $key" -H 'Content-Type: application/json' \
  --data-binary @"$run/body.json" "$GATEWAY_URL/v1/tasks" > "$run/created.json"
id=$(jq -er '.id | strings | select(length>0)' "$run/created.json")
echo "Task $id"
for i in {1..60}; do
  api "$GATEWAY_URL/v1/tasks/$id" > "$run/task-$i.json"
  state=$(jq -er '.status' "$run/task-$i.json")
  case "$state" in
    succeeded|failed|timed_out|cancelled) break ;;
  esac
  sleep 2
done
jq -e '.status=="succeeded" and .result.structured=={"total":42}' "$run/task-$i.json"
```

Check worker freshness even if readiness returns HTTP 200. Confirm expected profile/model
visibility, provider identity, task events and one usage record. The loop bounds poll count.
Enforce the agreed wall-clock limit independently. A client timeout leaves the server task
unresolved. Reconcile by ID or the saved identical body and key within the deduplication
window. Never rerun the entire example as a retry.

Verify the published API against the actual route and request parser. At baseline the app
uses `input.source_revision` and `DELETE /v1/tasks/{id}`. The guide proposes
`workspace_revision` and `POST /v1/tasks/{id}/cancel`. Test documented aliases with
separate disposable tasks. Verify effective revision and terminal state. Record compatibility
and flag silent field loss or an undocumented breaking change. Never substitute an admin API.

## 4. Execute the acceptance matrix

Run the ordinary cases first, then controlled faults, upgrade and rollback. For every row
record actual observations and evidence paths. Treat each clause as a separate assertion.

| ID | Exercise | Pass evidence |
| --- | --- | --- |
| A01 | Replay sanitized previous-client requests for tasks, sessions, files, cancellation, events and webhook delivery. Disconnect the event reader, resume from cursor. Have the receiver fail once then acknowledge. Test missing, revoked and valid app keys. | Old clients still parse responses. Unauthorized access fails. Ordered events reconcile to the final task. Verify webhook signature per contract and deduplicate redelivery by event identity. One logical completion. |
| A02 | Send identical bytes and key sequentially, concurrently and after a deliberately lost POST response. Repeat after API restart. Change one field with the same key. Repeat original key as B. | Same A task ID and one execution without faults, one charge and one final result. Changed body returns 409. B gets independent ownership. Count actual provider attempts as well as task rows. |
| A03 | Use B to request A's known task, events, input, cancellation, artifact, file, session, message append and deletion. Attempt A's file reference in B's own task. Repeat with roles reversed. | All denied without content or metadata disclosure. Original owner can still access unchanged objects. No unauthorized model run or admin access. |
| A04 | Restart API after accept, worker while queued and mid-run, then interrupt polling just before completion. Disconnect staging PostgreSQL briefly and restore. Restart caller with only saved task ID and key. | Health and readiness reflect the documented dependency state. Reattach to original task within recovery objective. One durable terminal result, no stuck lease, missing task or duplicate applied output. Reconcile any repeated provider spend. |
| A05 | Inject provider 429 with known reset on primary. Follow with a second request during cooldown and one after expiry. Test with a compatible authorized live fallback. | Same logical task, visible attempt history, accurate reset, skipped cooling account, valid structured result and expected primary eligibility after expiry. No fallback across application boundaries. |
| A06 | Repeat with only a primary or an incompatible fallback. Include account authentication failure and a request with a mandatory workspace capability. | Original typed failure and known reset preserved. No downgrade, unauthorized substitution or retry loop. Operator can identify the blocked account. |
| A07 | Submit invalid schema, valid nested schema and controlled malformed output. Exercise both corrected and persistently invalid responses. | Invalid input rejected before spend. At most one allowed repair. Only locally schema-valid output succeeds. Persistently invalid output has an actionable typed failure. |
| A08 | Put a random marker in turn one. Ask for it in turn two. Remove disposable native state and supply ordered visible context. Try concurrent appends, restart, expiry and deletion. | Correct marker and next step, explicit reconstruction status, deterministic ordering or documented conflict. No accidental cross-session recall. Deleted state inaccessible. |
| A09 | Run the source checks below on two revisions and the large checkout. Request a mismatched revision and exercise untrusted project config. | Correct marker and cited path for each commit, mismatch rejected, unchanged tree and no project configuration execution. No global trust. |
| A10 | Upload, attach, retrieve and hash fixtures. Test duplicate names, byte and count limits, unsupported type, expired reference and generated artifact download before and after expiry. | Correct bytes by ID, no overwrite, deterministic limit errors, bounded storage and inaccessible expired objects. Verify cleanup after the documented grace period. |
| A11 | Cancel queued and running tasks. Repeat cancel, race it with completion, disconnect client and poll again after a delayed provider response. | One terminal state wins. No overwrite or lingering runner. Queued cancellation consumes no provider call. Account for any work already started. |
| A12 | Simulate slow provider, network interruption, 5xx, CLI failure with empty stderr and 429 with and without reset. Exercise application quota separately. | Typed stage and correlation ID, bounded attempts and elapsed time, useful sanitized diagnosis. Unknown reset remains unknown. Caller quota cannot be bypassed through provider fallback. |
| A13 | Verify the runner network, secret mounts and environment variable names. Confirm the guard blocks a test-only sink on the host private address and a second Docker network while public provider access still works. Use a synthetic credential canary outside the runner. | Guard is active and bridge-matched; missing/mismatched readiness blocks work. Denied fixtures receive no connection. Canary absent from task, runner, artifacts, events, logs and console. No real support database contacted. Gateway's own PostgreSQL dependency remains functional. |
| A14 | Leave an old console tab on a lazy route. Deploy new assets in staging, navigate to an uncached old chunk, then simulate persistent chunk failure. | One automatic refresh for obsolete assets, usable current screen and no reload loop. Persistent failure gives recovery action. Verify browser network trace. |
| A15 | Run the load, mixed-version and rollback sequence below. | Both applications make progress within agreed targets. No lost accepted tasks, incompatible records, duplicate outputs or unexplained usage. Previous release serves the expanded schema. |

## 5. Deep checks for the first consumer

### Read-only Codex investigation

On the staging host with the shared test workspace root and the four variables expected by
[isolated-smoke.mjs](../scripts/isolated-smoke.mjs), review the script against the deployed
API and run `node scripts/isolated-smoke.mjs`. It creates and removes a temporary fixture
and can cancel a pending task. It uses a synthetic HEAD and checks one nonce. This proves
only the initial isolated read.

For the full A09 test, export each actual commit separately. Record the full SHA and a
manifest of relative paths, file modes and content hashes before and after. Ask Codex to
read the marker without revealing its value. Verify returned path, lines and marker against
the local checkout. Check the effective read-only mount and inert config sentinel through
runner evidence. Repeat with an approved large checkout and a known cross-file question.
Record startup time, elapsed time, peak disk, cleanup time and the evidence for the answer.
Repeat after cancellation and worker restart. No abandoned writable state or source changes.

### Private-network egress boundary

Provider-backed runner containers need public egress. Verify the host egress guard is active
before any internal support workload is sent. From a disposable runner on the provider bridge,
confirm HTTPS to a public test endpoint works and a test-only listener on the gateway host's
private address is unreachable. The guard must cover traffic addressed to the host and traffic
forwarded to another Docker network. Inspect the task container's network mode, environment
variable names and mount targets without printing values. Verify the worker refuses a task when
the readiness marker is absent or names a different bridge. Never probe a real database to test
this boundary; no database credential or support-specific configuration belongs in the gateway.

### Simulate a support investigation without installing Argus

Use a separate caller and public endpoints. Keep a small local ledger of immutable task
bodies, keys, IDs, masked observations, source SHA and checkpoints. Use a synthetic ledger
fixture with a randomized payment handle and separate application reference. No DB connection,
customer data, gateway business tools or actual ticket writes are needed.

1. Submit “Invoice 775 still shows unpaid” with a synthetic release snapshot. Require a
   structured decision containing an action, requested subject and evidence references.
   The first request should ask for invoice status. Withhold payment details.
2. Caller supplies observation E1 with open balance and random linked payment handle through
   a fresh task. Require the next request to use that exact handle. A hard-coded second
   request fails. Reject invented references in the harness.
3. Restart the caller after task acceptance. Resume polling the saved ID. Supply E2 as a
   masked CSV showing payment received but unapplied. Ask for a finding, evidence references,
   uncertainty, next action and customer draft. Verify both E1 and E2 and the code citation.
4. Add a later comment and E3 showing the payment has since been applied. Reconstruct the
   conversation without provider session state. Verify the new answer supersedes the old
   observation and preserves history. No reply, repair or closure occurs.
5. Repeat with the customer unknown and contradictory evidence. Expect an explicit gap or
   question. Record model quality separately from transport correctness. A failed consumer
   rehearsal requires investigation before starting Argus even if HTTP responses succeeded.

### Operator journeys

In desktop and narrow browser layouts, log in as operator and viewer. Inspect dashboard,
application, profile, account, usage, task details, events, files and sessions where exposed.
Follow the same IDs from success, queued, cancelled, malformed, rate-limited and failed runs.
Compare counts, timestamps, reset timezone, charges and status to API evidence. Verify filtering,
deep links, refresh, keyboard navigation, expired login, reconnect and logout. Confirm the
viewer cannot mutate configuration through UI or API. Capture sanitized screenshots and
console errors. Ask an operator to explain a failure and next step without database edits.

## 6. Load, release recovery and cleanup

- Run existing [load](../scripts/load.sh) and [reliability](../scripts/reliability.sh)
  suites in an isolated checkout with disposable Compose resources. Label them separately
  from deployed tests. Review their fixtures and resource changes before use.
- On the candidate, use the controlled provider for volume. Warm up, run one caller, then
  two apps at half and full approved concurrency. Hold each stage for five minutes if budget
  permits. Queue long A tasks alongside short B tasks. Exercise one bounded over-limit request.
  Stop on budget, growing backlog beyond recovery target or starvation. Drain between stages.
- Measure queue wait, provider time, end-to-end p50/p95, completion rate, throttles, retries,
  usage, errors, memory and disk. Count unique accepted IDs against terminal and outstanding
  IDs. Report sample sizes and timeouts. Reconcile every accepted ID after drain.
- Rehearse previous release → additive migrations → compatible mixed API/worker versions →
  candidate → previous images with expanded schema. Use the operator's tested release commands
  and disposable backup. Keep old and new callers active. Drain or recover active work before
  replacing workers. Verify old task retrieval, new submission, files, readiness and console
  at every stage. Restore the candidate and repeat smoke. Record commands and recovery times.
- Reconcile remaining tasks. Remove only owned test resources after evidence collection.
  Revoke temporary keys, remove test webhooks and injected faults, restore test settings and
  verify no leaked runners, files or queued work. Confirm usage and final image digests.
- Attach the completed run sheet, provider capability table, sanitized evidence, defects,
  rollback proof and final decision. State who approved the decision and when. Passing
  authorizes the next integration milestone only. Production rollout remains separate.
