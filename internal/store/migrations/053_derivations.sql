-- +goose Up
-- Derived document artifacts (issue #69). Keyed so a change to the source bytes, the adapter revision or
-- the parameters can never reuse an old artifact; scoped to one workspace so reuse never crosses an
-- authorization boundary; expires and is deleted with its workspace.
CREATE TABLE document_derivations (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    source_path TEXT NOT NULL,
    source_sha256 TEXT NOT NULL,
    adapter TEXT NOT NULL,
    adapter_revision TEXT NOT NULL,
    params_digest TEXT NOT NULL,
    complete BOOLEAN NOT NULL,
    artifact JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    UNIQUE (workspace_id, source_path, source_sha256, adapter, adapter_revision, params_digest)
);

-- +goose Down
DROP TABLE document_derivations;
