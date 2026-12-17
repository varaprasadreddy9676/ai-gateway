# Files and artifacts

The gateway stores file bytes in `GW_FILES_DIR` (default `/data/files`) under
their SHA-256 digest. PostgreSQL stores ownership and lifecycle metadata. Keep
the storage directory on persistent storage and private to the gateway process.

`GW_FILE_MAX_BYTES` sets the maximum bytes per uploaded or generated file
(default 25 MiB). `GW_TASK_FILES_MAX_BYTES` sets the maximum combined input bytes
resolved for one task (default 200 MiB). Metadata and blobs expire after seven
days; `GW_FILE_RETENTION` accepts a Go duration such as `168h` to change that.
The `files.Cleanup(ctx, now)` function removes expired rows and any blob
with no remaining metadata reference; the caller is responsible for scheduling
it.

All routes below use an application key in `Authorization: Bearer gwk_…`.
File IDs are scoped to their owning application: another application receives
the same 404 as an unknown ID.

## Upload and retrieve

`POST /v1/files` accepts `multipart/form-data`, with one or more file parts. The
response is an array of `{ "id", "name", "size" }` objects. Client filenames
are reduced to safe basenames. Individual files over the configured limit are
rejected.

`GET /v1/files/{id}` returns file metadata. `GET /v1/files/{id}/content` streams
the bytes as an attachment. `DELETE /v1/files/{id}` removes the application's
metadata reference and returns 204; `files.Cleanup` reclaims the content blob
after no metadata references it.

Pass uploaded IDs in `input.file_ids` when submitting a task. The gateway checks
that each file belongs to the calling application and has kind `input`, checks
the combined configured input size limit, and rejects duplicate workspace names
across uploaded and inline files. The worker resolves the stored blobs and
copies them read-only into `/workspace` using their sanitized basenames.

## Artifacts

Regular files under `/out` are recorded as task artifacts after a successful
runner invocation. Symlinks and special filesystem entries are refused.
`GET /v1/tasks/{id}/artifacts` returns application-scoped artifact metadata;
download each artifact with `GET /v1/files/{id}/content`.

## Repository inputs

`files.FetchRepo(ctx, url, ref, dest)` accepts HTTPS URLs only and clones a
single shallow branch without submodules. A local CONNECT proxy checks every DNS
answer and connects to a checked public address, preventing private, loopback,
link-local, and metadata address access. The clone has a 120 second deadline and
a 500 MiB content limit. The caller supplies a destination path that does not
already exist.


## Snapshots: pinned, revocable bundles of uploaded files

`POST /v1/snapshots` with `{"file_ids":[...],"tenant":"optional","ttl_seconds":86400}` pins already uploaded input files into an immutable bundle and returns `id` and `digest` (SHA-256 over the sorted `file id:content sha256` pairs). Snapshots belong to the calling application, never outlive their shortest-lived file, and last at most 30 days. `GET /v1/snapshots/{id}` shows one; `DELETE /v1/snapshots/{id}` revokes it.

Submit a task with `input.snapshot_id` (and optionally `input.snapshot_digest` to require identical content, and `input.tenant` when the snapshot has a tenant). The files are added to the task as read-only inputs. The snapshot is authorized twice: when the task is submitted, and again immediately before the task is dispatched. A revoked or expired snapshot fails a queued task with `snapshot_unavailable` and no runner container is started; a retry or fallback re-reads the same files by content digest, so every attempt sees identical bytes or fails clearly, never a newer version. A task that is already running keeps the inputs it was given. A different application or a different tenant gets `404`, as if the snapshot did not exist.

Scope of this release: snapshots bundle uploaded files, so remote clients without shared host paths can use them. Pinning of mutable host mounts, changed-path diffs between snapshots and snapshot reference counting are not implemented; host-mounted workspaces keep their existing `source_revision` Git verification and are not claimed to be reproducible.

## Persistent workspaces (`/v1/workspaces`)

A workspace is an application-scoped, quota-bound store the caller fills through the API and reads back; what the files mean stays with the caller. Bytes live under `GW_WORKSPACES_DIR` (default `/data/workspaces`) and are only reached through `os.Root`, so a crafted path or symlink cannot leave the workspace. Another application always gets 404.

- **Lifecycle:** `POST /v1/workspaces` (idempotent with `Idempotency-Key`; `quota_bytes` default 100 MiB, ceiling `GW_WORKSPACE_MAX_QUOTA_BYTES` 1 GiB; optional `expires_in_seconds`), `GET` (paginated by `limit`/`after`), `GET|PATCH|DELETE /v1/workspaces/{id}`. Delete marks the workspace deleting, removes the bytes, then the row; a failed removal is retried every five minutes, and expired workspaces are cleaned the same way.
- **Files:** `GET /tree?prefix=&limit=&after=` lists path, size, SHA-256 and revision. `GET|PUT|DELETE /files/{path}` read (with `ETag`, `X-File-Revision`, `X-Workspace-Revision`; `?meta=1` for JSON), atomically replace and delete. An existing empty file is 200 with no body; a missing path is 404. `PUT` is bounded by `GW_FILE_MAX_BYTES` and the quota.
- **Revisions:** every mutation increments the workspace revision. Send `X-Expected-Revision` to make a write or delete conditional (409 `revision_conflict` if the workspace moved).
- **Append:** `POST /append/{path}` requires `Idempotency-Key`, appends the payload bytes exactly as sent (no delimiter or newline is inserted), creates a missing file, and replays the original outcome for an exact repeat before checking any expected revision. The same key with another payload is 409.
- **Paths:** plain relative paths only: no `.`/`..`/empty segments, no backslashes, no leading slash, at most 512 characters.
- **Quota:** accounting and the revision check run under a row lock together with the file change, so used bytes, file count and file contents agree.

Not implemented yet (issues #61–#64 stay open): attaching a workspace to a task by id and revision, multiple pinned mounts per task, importing an authorized uploaded file by id, manifest/delta synchronisation (#63), per-grant delegation, and an orphan sweep for directories whose row was lost.

### Delta synchronisation (#63)

`POST /sync/plan` takes a manifest (`path`, `size`, `sha256`; at most `GW_SYNC_MAX_ENTRIES`, default 10000) and returns `missing`, `changed`, `unchanged`, `removal_candidates`, `need_upload` and `already_staged`. `PUT /sync/stage/{sha256}` stores bytes after verifying the digest (a mismatch stages nothing). `POST /sync/commit` applies the manifest under the workspace lock against an optional `base_revision`; it supports `dry_run`, refuses until all bytes are staged (staged bytes persist, so an interrupted sync resumes), and deletes files absent from the manifest only with `"mirror": true`. Content already in the workspace under the same digest is reused without upload; the response reports `bytes_transferred` and `bytes_reused`. Staging is per workspace, so deduplication never crosses authorization boundaries, and staged bytes older than an hour are removed by the cleanup pass. Equal digests prove the bytes are unchanged, not that an earlier model answer built from them is still valid. The plan report is paged by path (`?limit`, default 5000, max 20000; `?after`; `counts`, `truncated`, `next_after`); the *request* manifest stays one bounded body, and a commit always acts on the whole manifest. If a commit fails after files were swapped, the previous bytes are restored; a restore that itself fails returns 500 `rollback_incomplete` with the paths and logs them. Not done: crash-atomicity if the process dies mid-swap (previous bytes remain under `.staging` but nothing replays them automatically).

### Mounting several workspaces in one task (#64)

`POST /v1/tasks` accepts `input.workspaces: [{"id","alias","revision"?,"mode"?}]`. Each workspace appears read-only inside the sandbox at `/mounts/<alias>`; results go to `/out` as before.

- **Validation (all-or-nothing):** aliases are 1-32 lowercase letters, digits, `_`, `-`; duplicates and reserved names (`workspace`, `inputs`, `out`, `source`, `tmp`, `scratch`, `mounts`, ...) are rejected; only `mode: read` exists; the whole request fails with 404 `workspace_not_found` if any workspace is missing, expired or another application's, and nothing is queued. Not combinable with `workspace`, `workspace_mode`, `source_revision`, `session_id` or write/copy flags (the single-workspace path is unchanged). Limits: `GW_TASK_MAX_MOUNTS` (8), `GW_TASK_MAX_MOUNT_BYTES` (1 GiB), `GW_TASK_MAX_MOUNT_FILES` (50000).
- **Pinning:** the response task input stores the resolved manifest (workspace, revision, manifest digest, mount path). A workspace keeps only its current bytes, so an older `revision` can be pinned only if you retained it first: `POST /v1/workspaces/{id}/revisions` (`{ttl_seconds?}`, default 7 days) hard-links the current revision into `.retained/<id>/<rev>`; `GET` lists, `DELETE /{rev}` releases. Retained revisions are immutable (files are only replaced by rename), limited to `GW_WORKSPACE_MAX_RETAINED` (5) per workspace, expire on schedule and go with the workspace. They share storage with live files until those change and are not counted in the quota. Pinning an unretained older revision is 409 `revision_unavailable`; omit `revision` to pin the current one. If a retained revision is released or expires before a queued task dispatches, the task ends as `workspace_unavailable`. At dispatch the worker re-checks each workspace and its revision; if anything changed the task ends as `workspace_unavailable` before any runner starts. The agent then sees an immutable hard-link view built for that attempt (files are only ever replaced by rename), so writes during the run are not visible to it. Staging data is excluded and symlinks are refused.
- **Not done:** writable mounts, per-grant delegation, recording the mount manifest on attempts/artifacts beyond the task input, fallback-permission tests across engines, and an end-to-end test that an agent actually reads `/mounts/<alias>` (the worker is tested to refuse stale pins; the mount path itself is covered by the hard-link unit test, not by a live container). The views live under `GW_WORKSPACES_DIR/.views` and must be on the same filesystem as the workspaces; the Docker host must see that directory at the same path.

## Importing an uploaded file

`POST /v1/workspaces/{id}/import` with `{file_id, path, expected_revision?}` copies a file you uploaded through `/v1/files` into the workspace. It uses the same atomic write as `PUT`, so the workspace quota, `GW_FILE_MAX_BYTES` and the revision check apply. A file id that is deleted, expired or belongs to another application returns `404 file_not_found`. The result is an ordinary workspace file; later changes to the upload do not affect it.

### Mount verification

`internal/tasks/workspace_mounts_test.go` runs real runner containers (the deterministic fake CLI, no credentials) and checks that a mounted workspace is readable at `/mounts/<alias>`, cannot be written, that the task sees only the aliases it was given, that two jobs sharing one manual see only their own private workspace, that a failed mount preparation leaves no runner and no `.views` directory behind, and that a revision change before dispatch stops the task. Writable mounts are not supported: a task cannot change a workspace, and results leave through `/out` artifacts.

The resolved manifest is returned with the task as `input.workspace_mounts` (id, alias, pinned revision, `mode: "read"`, `manifest_digest`, `mount_path`, file and byte counts). Clients that still send the single `input.workspace` field are unchanged (covered by `TestTaskReadsMountedWorkspace` and the `TestWorkspace*` tests); mixing the two is rejected with `invalid_task`.
