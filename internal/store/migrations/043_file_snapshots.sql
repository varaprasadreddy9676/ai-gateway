-- +goose Up
-- Immutable, revocable bundles of uploaded files (issue #22). A snapshot pins file ids and their
-- content digests for one application, optionally for one tenant, until it expires or is revoked.
CREATE TABLE IF NOT EXISTS file_snapshots (
    id             TEXT PRIMARY KEY,
    application_id TEXT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    tenant         TEXT NOT NULL DEFAULT '',
    file_ids       TEXT[] NOT NULL,
    digest         TEXT NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at     TIMESTAMPTZ NOT NULL,
    revoked_at     TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS file_snapshots_app_idx ON file_snapshots (application_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS file_snapshots;
