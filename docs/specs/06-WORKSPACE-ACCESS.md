# 6. Generic workspace access

Status: proposed. Priority: follow-up.

## Goal

Let any application expose a checkout to the gateway runner without app-specific chmod/copy bridges.
The gateway should provide a generic, auditable way to prepare read access and explicitly grant write
access, without embedding application paths in gateway code.

## Problem

Argus and the gateway run as different Unix users. Argus created `0700` job directories, so the
gateway could not traverse them until the app-side bridge chmodded parents/source. That is correct
for isolation but should be a gateway capability, not app logic.

## Design

### Application settings

Add to `applications`:

```text
workspace_access_mode text not null default 'none'   -- none | acl_read | acl_write
workspace_runner_uid  integer                        -- default 1000
workspace_runner_gid  integer                        -- default 1000
```

- `none`: current behavior; app must make paths accessible itself.
- `acl_read`: gateway may apply read/traverse ACLs to a requested workspace.
- `acl_write`: also grants write to the runner UID for explicit writable tasks.

The UID/GID identify the runner account (the task container user), not the gateway API process.

### Admin API

`POST /admin/v1/applications/{id}/workspace-access/apply`

```json
{
  "root": "/var/lib/app/workspaces",   // must equal GW_WORKSPACE_ROOT or be under it
  "path": "job-123/source",            // relative, optional: apply to one job
  "recursive": true
}
```

Behavior:

- Validate root equals the configured read root; path is relative and inside it.
- `acl_read`: apply `u:<uid>:rX` and default ACL for directories; do not add write bits.
- `acl_write`: for an explicit writable path only; add `rwX` for dirs and `rw` for files; never apply
  recursively to the read-only root without an explicit path.
- Run as a controlled worker operation, not a shell string. Use `setfacl`/syscall; no app command.
- Return counts and a job/operation ID; audit it (`workspace_access.apply`).
- Refuse symlinks that escape the root; resolve real paths.

`GET /admin/v1/applications/{id}/workspace-access` returns mode, uid/gid, roots and last operation.

### Runner validation

Before starting a task, verify the runner UID can stat/read the workspace (and write if requested).
If not, return `403 workspace_permission_denied` with a hint to run the access operation, instead of a
generic `400 invalid_workspace`.

## Frontend

App Settings → Workspace access:

- Mode select (`None`, `Read-only ACL`, `Read/write ACL`).
- Runner UID/GID fields (default 1000).
- Roots list (read-only from runtime settings).
- "Prepare access" action with root/path picker; confirmation explains it changes filesystem ACLs.
- Last operation status, counts, time, operator; link to audit.
- Warning that write ACLs are only for explicit writable tasks and are audited.

Task/Request detail shows `workspace_permission_denied` with a link to this panel.

## Tests

- ACL read on a 0700/0600 tree lets the runner read; parent traversal works.
- ACL write only on explicit path; read-only task cannot write.
- Symlink/traversal attempt rejected.
- Permission denied returns 403 and a useful code, not 400.
- Audit entry created; frontend confirmation/error states.

## Non-goals

- Running tasks as arbitrary app UIDs (separate future feature).
- Copying workspaces by default.
- Granting access outside the configured root.
