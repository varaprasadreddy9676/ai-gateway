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
