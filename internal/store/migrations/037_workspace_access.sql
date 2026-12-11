-- +goose Up
ALTER TABLE applications
    ADD COLUMN IF NOT EXISTS workspace_access_mode TEXT NOT NULL DEFAULT 'none'
        CHECK (workspace_access_mode IN ('none', 'acl_read', 'acl_write')),
    ADD COLUMN IF NOT EXISTS workspace_runner_uid INTEGER NOT NULL DEFAULT 1000
        CHECK (workspace_runner_uid >= 0),
    ADD COLUMN IF NOT EXISTS workspace_runner_gid INTEGER NOT NULL DEFAULT 1000
        CHECK (workspace_runner_gid >= 0);

CREATE TABLE IF NOT EXISTS workspace_access_ops (
    id TEXT PRIMARY KEY,
    application_id TEXT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    actor TEXT NOT NULL,
    mode TEXT NOT NULL CHECK (mode IN ('acl_read', 'acl_write')),
    runner_uid INTEGER NOT NULL,
    runner_gid INTEGER NOT NULL,
    root_path TEXT NOT NULL,
    rel_path TEXT NOT NULL DEFAULT '',
    resolved_path TEXT NOT NULL,
    recursive BOOLEAN NOT NULL DEFAULT true,
    dirs_updated INTEGER NOT NULL DEFAULT 0,
    files_updated INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL,
    error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS workspace_access_ops_app_idx ON workspace_access_ops (application_id, created_at DESC);
