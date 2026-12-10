# Runner trust model

Only `gw-worker` receives the Docker socket. It creates short-lived runner containers with dropped Linux capabilities and account state mounted into a dedicated volume; the gateway API has no Docker client or socket access. The worker and Docker host are trusted operators because Docker socket access is effectively host-level access. Runner containers execute the official, unmodified CLI binaries as UID 1000. Subscription-authenticated sign-in and agent tasks use the `gw-agents` bridge for vendor access; other tasks default to no network. The worker is not attached to `gw-agents`, and inter-container communication on that bridge is disabled; subscription containers retain internet egress. Protect the generated `master-key`: it encrypts API credentials at rest, and losing it makes those credentials unreadable. Each subscription account is intended for its owner's own use; do not pool accounts or route unrelated users through subscription credentials.

## The container is the sandbox

Each task runs in its own hardened container: read-only root filesystem, no Linux capabilities, `no-new-privileges`, a non-root user (UID 1000), a process limit, a configurable memory limit (`GW_TASK_MEMORY`, default 2 GiB), and only the task's files. Captured stdout defaults to 8 MiB and stderr to 64 KiB (`GW_TASK_STDOUT_MAX_BYTES` and `GW_TASK_STDERR_MAX_BYTES`); when either exceeds its cap, the retained tail is marked as truncated. Artifact capture keeps regular files from `/out` only (links and special files are dropped), at most 100 files and 100 MiB total by default (`GW_TASK_ARTIFACT_MAX_COUNT`, `GW_TASK_ARTIFACT_MAX_BYTES`). `/out` is a host folder under `GW_RUNNER_TMP_DIR`, not tmpfs, because Docker discards tmpfs contents when the container stops. Known limit: while a task runs, it can write to that folder until the task's timeout; put `GW_RUNNER_TMP_DIR` on a volume with a size limit if that matters.

The CLIs' own sandboxes can't start inside it, because they need kernel features the container denies. So Codex runs with `--sandbox danger-full-access` and `approval_policy="never"`: it may run commands, but only inside the container. Claude Code is limited to the `Read`, `Glob` and `Grep` tools.

Credential files are copied using only regular-file sources; symlinks and special files are skipped, including entries inside agy's keyring directory. The task and helper containers receive no Docker socket. Helper, login, and volume-preparation containers use read-only roots, no-new-privileges, process and memory caps, and isolated networking except subscription login.

Uploaded input files are limited to 1 GiB of stored metadata per application by default (`GW_FILE_APP_QUOTA_BYTES`); over-quota uploads return `413 quota_exceeded`. The worker runs expired-file cleanup at startup and every five minutes. Login input rows are deleted immediately after delivery and when the login ends. CLI event and error text is passed through login redaction before persistence. API key decryption failures abort model synchronization and are logged.

Admin requests require the `Bearer ` prefix; comparisons use constant-time hashes. The HTTP server has header, request-read, and idle timeouts; it leaves write timeout unset for SSE. SSE task streams close after delivering the terminal event.

The `0644` mode on secret files is intentional: the bind-mounted secret directory is `0700`, while the container process runs as UID 1000 and needs to read the files. The directory boundary prevents other host users from traversing to them.

Known limitation (F-09): a cloned database can carry the stored `gw.instance` identifier into another deployment, which can weaken instance-scoped orphan cleanup. Keep database clones isolated and rotate the instance identifier before running workers against a clone.

Known trade-off: subscription accounts need internet access, and each run holds a copy of the account's sign-in files. A malicious prompt could get the agent to read that copy and send it out. Only give an application access to accounts you trust it with, and treat task input from untrusted sources with care.
