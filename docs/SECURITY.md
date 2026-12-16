# Runner trust model

Only `gw-worker` receives the Docker socket. It creates short-lived runner containers with dropped Linux capabilities and account state mounted into a dedicated volume; the gateway API has no Docker client or socket access. The worker and Docker host are trusted operators because Docker socket access is effectively host-level access. Runner containers execute the official, unmodified CLI binaries as UID 1000. Subscription-authenticated sign-in and agent tasks use the `gw-agents` bridge for vendor access; other tasks default to no network. The worker is not attached to `gw-agents`, and inter-container communication on that bridge is disabled. The agent bridge has public internet egress for provider access, with private, loopback, link-local and special-use IPv4 destinations denied by host `INPUT` and `DOCKER-USER` firewall rules. Install and keep the [agent egress guard](../deploy/host/README.md) active before starting workers. Without that host guard, a provider-enabled task can reach private network addresses; do not run support or customer workloads. Protect the generated `master-key`: it encrypts API credentials at rest, and losing it makes those credentials unreadable. Each subscription account is intended for its owner's own use; do not pool accounts or route unrelated users through subscription credentials.

## The container is the sandbox

Each task runs in its own hardened container: read-only root filesystem, no Linux capabilities, `no-new-privileges`, a non-root user (UID 1000), a process limit, a configurable memory limit (`GW_TASK_MEMORY`, default 2 GiB), and only the task's files. Captured stdout defaults to 8 MiB and stderr to 64 KiB (`GW_TASK_STDOUT_MAX_BYTES` and `GW_TASK_STDERR_MAX_BYTES`); when either exceeds its cap, the retained tail is marked as truncated. Artifact capture keeps regular files from `/out` only (links and special files are dropped), at most 100 files and 100 MiB total by default (`GW_TASK_ARTIFACT_MAX_COUNT`, `GW_TASK_ARTIFACT_MAX_BYTES`). `/out` is a host folder under `GW_RUNNER_TMP_DIR`, not tmpfs, because Docker discards tmpfs contents when the container stops. Known limit: while a task runs, it can write to that folder until the task's timeout; put `GW_RUNNER_TMP_DIR` on a volume with a size limit if that matters.

The CLIs' own sandboxes can't start inside it, because they need kernel features the container denies. So Codex runs with `--sandbox danger-full-access` and `approval_policy="never"`: it may run commands, but only inside the container. Claude Code is limited to the `Read`, `Glob` and `Grep` tools.

Credential files are copied using only regular-file sources; symlinks and special files are skipped, including entries inside agy's keyring directory. The task and helper containers receive no Docker socket. Helper, login, and volume-preparation containers use read-only roots, no-new-privileges, process and memory caps, and isolated networking except subscription login.

Uploaded input files are limited to 1 GiB of stored metadata per application by default (`GW_FILE_APP_QUOTA_BYTES`); over-quota uploads return `413 quota_exceeded`. The worker runs expired-file cleanup at startup and every five minutes. Login input rows are deleted immediately after delivery and when the login ends. CLI event and error text is passed through login redaction before persistence. API key decryption failures abort model synchronization and are logged.

Admin requests require the `Bearer ` prefix; comparisons use constant-time hashes. The HTTP server has header, request-read, and idle timeouts; it leaves write timeout unset for SSE. SSE task streams close after delivering the terminal event.

The `0644` mode on secret files is intentional: the bind-mounted secret directory is `0700`, while the container process runs as UID 1000 and needs to read the files. The directory boundary prevents other host users from traversing to them.

Known limitation (F-09): a cloned database can carry the stored `gw.instance` identifier into another deployment, which can weaken instance-scoped orphan cleanup. Keep database clones isolated and rotate the instance identifier before running workers against a clone.

Known trade-off: subscription accounts need public internet access, and each run holds a copy of the account's sign-in files. A malicious prompt could get the agent to read that copy and send it to a public endpoint. Only give an application access to accounts you trust it with, and treat task input from untrusted sources with care. The private-network egress guard does not prevent public data exfiltration.

## Workspace mounts

Tasks can mount a host directory at `/workspace` instead of copying files in. There are two
roots:

- `GW_WORKSPACE_ROOT`: read-only mounts. Empty disables them unless a writable root is set.
- `GW_WORKSPACE_RW_ROOT`: writable mounts, opt-in per application with `allow_workspace_writes`.

A read request resolves under the read-only root first and then under the writable root, so a
working copy there can also be read. A writable request (`input.workspace_write`) resolves only
under the writable root, so it can never point at the read-only root. Paths must be relative,
contain no `..`, and resolve via `filepath.EvalSymlinks` to a directory inside the chosen root;
`gw` checks at submit time and the runner checks again before starting the container.

The bind is mounted read-only unless the task explicitly asked to write and the application is
permitted to. With no workspace, `/workspace` is the temporary input directory and is always
read-only.

Writable mounts are a real risk: a prompt-injected agent can modify or delete anything the
container user can reach under that directory, including files that other processes trust. Use
a dedicated writable root containing disposable working copies, not your only checkout and not
a directory holding secrets or credentials. Ensure UID 1000 can write it.

Copy mode (`input.workspace_copy`) avoids that risk entirely: the worker duplicates the source
into its task temp directory, mounts only the copy writable, and writes `changes.diff` and
`changes.txt` into `/out`. The host directory is never writable. The copy is world-writable
inside the worker's temp directory so the sandbox user can edit it, and it is removed with the
task directory; a crashed worker can leave it under `GW_RUNNER_TMP_DIR` until cleanup. Prefer
copy mode over writable mounts for any application you do not fully trust. The rest of the
container remains read-only, capability-free and non-root.

## Custom CLI agents

The `custom` engine runs an admin-supplied argv array inside the same task container as the
built-in agents. The command is never passed through a shell, so untrusted task text cannot inject
commands; the operator who can edit accounts can still run any binary available in the runner image
and should be treated as trusted. The container (read-only root, no capabilities, mounted workspace)
remains the boundary. `network` is `none` by default; `api_key` accounts get the agent network and
the key is injected only into the configured `api_key_env`. `state_paths` copies only the named
files, rejecting absolute paths, `..`, and symlinks. A custom subscription account's
`login_command`, `logout_command` and `health_command` run in the account volume with the agent
network and a TTY; they are admin-supplied argv, never shell-interpreted. See [CUSTOM-ENGINES.md](CUSTOM-ENGINES.md).

## Agent execution policy

A profile may carry a `policy` (`sandbox`, `allowed_tools`) that is forwarded to the CLI agent.
It changes what the agent may do **inside** the task container; the container remains the
isolation boundary:

- `sandbox` selects Codex's own sandbox mode (`read-only`, `workspace-write`,
  `danger-full-access`). The default stays `danger-full-access` because the container is the
  boundary; narrower modes are useful to reduce accidental writes in the task workspace, and
  `read-only` will make agents that need to write fail.
- `allowed_tools` replaces Claude Code's default `Read,Glob,Grep`. Widening it (for example
  `Bash`, `Edit`, `Write`) gives the model more power inside the container; only do that for
  profiles and applications you trust.
- Approval prompts are never interactive: execution is unattended, so the approval policy stays
  `never`. The policy cannot escape the container, mount additional host paths, or widen the
  network; workspace mounts remain governed by `allow_workspaces`/`allow_workspace_writes`.

## Persisted logs

The console log view stores structured records in `log_events`, readable only with the admin token.
It is separate from stderr and is pruned by `GW_LOG_RETENTION` (default 24h). Only warnings and
errors are stored by default (`GW_LOG_STREAM_LEVEL`), because INFO request lines are high volume.
Do not log credentials or request bodies at these levels; attributes are stored as structured JSON.
The queue drops records under pressure instead of blocking the service.

## Interactive task input

`POST /v1/tasks/{id}/input` accepts at most 4000 characters, stores the text in `task_inputs` for
delivery and records an `input` task event. The text is visible to the application's task trace and
the admin console; do not use it to pass long-lived credentials. A task only accepts input when
its account is a custom CLI with `interactive: true` and the task is still running.

## Task event payloads

`tool_call`, `tool_result`, and `reasoning` events carry agent commands, tool arguments and output.
They are bounded to 4 KiB per string and credential-redacted before being stored, so an API key
echoed by a command does not end up in the trace. The final task result remains unredacted by
design; enable `GW_TRACE_BODIES` only when you need captured prompts and responses, and treat the
trace database as sensitive.

## Webhooks

Webhook targets are administrator-configured, so the operator is trusted; the gateway still
refuses credentials in the URL, refuses redirects, and requires `https` to a public host unless
`GW_WEBHOOK_ALLOW_PRIVATE` is set. Deliveries are signed with HMAC-SHA256 over
`"<timestamp>.<body>"` in `X-Gateway-Signature`, with the timestamp in `X-Gateway-Timestamp`; the
signing secret is encrypted at rest with `GW_MASTER_KEY_FILE` and is never returned by the API.
Delivery is at-least-once with up to five attempts for transport errors, `429` and `5xx`.
Receivers must verify the signature and be idempotent on `task_id` and `event`.

## Activity trace data

Task instructions, inline file text, uploaded-file references and their names/sizes, output schemas, execution events, final answers, structured output, usage and artifacts are stored in the gateway database or file store. Administrators can inspect this material in Activity; do not submit secrets or personal data unless that retention and access are appropriate for your deployment. Task input and results remain in the database until the corresponding records are removed by an operator or database retention policy. Uploaded file blobs expire after 7 days by default (`GW_FILE_RETENTION` changes the duration); expired files are removed by the worker cleanup loop. The task trace retains uploaded file IDs, names and sizes with the task record, but an expired blob can no longer be downloaded.

For direct model-gateway chat completions, request messages and response text are stored with request metadata when `GW_TRACE_BODIES` is enabled. Those bodies follow request record retention: they remain until the request record is removed by an operator or database retention policy. Content tracing is opt-in and off by default in every environment: set `GW_TRACE_BODIES=true` to enable it. Existing deployments that relied on the old development default must set it explicitly. The setting affects new requests only; existing trace bodies are not removed automatically.

## Payload retention

The gateway separates three kinds of data. **Operational metadata** (status, timing, token counts, cost, account, error type) is kept until `GW_REQUEST_RETENTION` and `GW_TASK_RETENTION` remove it. **Transient job payloads** (task input, results, error text, task events and the traced bodies that belong to them) exist because a durable task needs stored input. **Trace content** (prompts and responses of direct requests) exists only when `GW_TRACE_BODIES=true`; it is off by default.

Payload retention is the time after a task finishes (or after a traced request) before its content is removed. The operator sets a ceiling with `GW_PAYLOAD_RETENTION_MAX` (default `720h`). An application can shorten it with `payload_retention_seconds` on `PUT /admin/v1/applications/{id}` (admin role only, audited as `application.retention_update`); a value above the ceiling is rejected, `-1` inherits the ceiling, and the effective value is always the smaller one, so no application can widen the deployment policy or affect another application. `0` means metadata only: no trace content is stored and durable tasks are refused with `409 retention_incompatible`.

The worker scrubs expired content every hour: finished (succeeded, failed, timed-out, cancelled) tasks lose input, result and error text and keep status and error type; task event data and their traced bodies are cleared. Running and queued tasks keep their input until they finish. The job is idempotent, so a restart during cleanup resumes on the next run. Uploaded files (`GW_FILE_RETENTION`), sessions (`GW_SESSION_RETENTION`), logs and database backups have their own settings; backups keep whatever the database held when they were taken and must be rotated by the operator. Data held by the model provider is governed by the provider's own policy and is outside the gateway.

Existing deployments: migration 041 adds the policy with every application inheriting the ceiling, so nothing is removed earlier than before unless `GW_PAYLOAD_RETENTION_MAX` is lowered. Content tracing, which used to default on outside production, is now off unless enabled.
