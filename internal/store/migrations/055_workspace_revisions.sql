-- +goose Up
-- Retained workspace revisions (issue #64): an explicitly retained revision is kept as an immutable
-- hard-link tree so a task can pin it after the workspace has moved on.
CREATE TABLE workspace_revisions (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    revision BIGINT NOT NULL,
    manifest_digest TEXT NOT NULL,
    file_count INTEGER NOT NULL,
    bytes BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (workspace_id, revision)
);

-- +goose Down
DROP TABLE workspace_revisions;
