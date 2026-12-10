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

