# Runner trust model

Only `gw-worker` receives the Docker socket. It creates short-lived runner containers with dropped Linux capabilities and account state mounted into a dedicated volume; the gateway API has no Docker client or socket access. The worker and Docker host are trusted operators because Docker socket access is effectively host-level access. Runner containers execute the official, unmodified CLI binaries as UID 1000. Subscription-authenticated sign-in and agent tasks use the `gw-agents` bridge for vendor access; other tasks default to no network. Protect the generated `master-key`: it encrypts API credentials at rest, and losing it makes those credentials unreadable. Each subscription account is intended for its owner's own use; do not pool accounts or route unrelated users through subscription credentials.

## The container is the sandbox

Each task runs in its own hardened container: read-only root filesystem, no Linux capabilities, `no-new-privileges`, a non-root user (UID 1000), a process limit, and only the task's files. That container is the isolation boundary.

The CLIs' own sandboxes can't start inside it, because they need kernel features the container denies. So Codex runs with `--sandbox danger-full-access` and `approval_policy="never"`: it may run commands, but only inside the container. Claude Code is limited to the `Read`, `Glob` and `Grep` tools.

Known trade-off: subscription accounts need internet access, and each run holds a copy of the account's sign-in files. A malicious prompt could get the agent to read that copy and send it out. Only give an application access to accounts you trust it with, and treat task input from untrusted sources with care.

## Activity trace data

Task instructions, inline file text, uploaded-file references and their names/sizes, output schemas, execution events, final answers, structured output, usage and artifacts are stored in the gateway database or file store. Administrators can inspect this material in Activity; do not submit secrets or personal data unless that retention and access are appropriate for your deployment. Task input and results remain in the database until the corresponding records are removed by an operator or database retention policy. Uploaded file blobs expire after 7 days by default (`GW_FILE_RETENTION` changes the duration); expired files are removed by the worker cleanup loop. The task trace retains uploaded file IDs, names and sizes with the task record, but an expired blob can no longer be downloaded.

For direct model-gateway chat completions, request messages and response text are stored with request metadata when `GW_TRACE_BODIES` is enabled. Those bodies follow request record retention: they remain until the request record is removed by an operator or database retention policy. The setting defaults on for local development and off when `GW_ENV=production` or `GW_ENV=prod`. Set `GW_TRACE_BODIES=false` to disable body capture explicitly or `true` to enable it. The setting affects new requests only; existing trace bodies are not removed automatically.
