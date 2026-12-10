-- +goose Up
CREATE TABLE files (
    id text PRIMARY KEY,
    application_id text NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    task_id text REFERENCES tasks(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('input','artifact')),
    name text NOT NULL,
    size bigint NOT NULL CHECK (size >= 0),
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    content_type text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX files_application_id ON files(application_id, created_at);
CREATE INDEX files_task_artifacts ON files(task_id, created_at) WHERE kind='artifact';
CREATE INDEX files_sha256 ON files(sha256);

-- +goose Down
DROP TABLE files;
