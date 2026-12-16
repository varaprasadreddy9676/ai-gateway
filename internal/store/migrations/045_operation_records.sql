-- +goose Up
-- Idempotency and status records for direct (task-less) paid operations (issue #24).
CREATE TABLE IF NOT EXISTS operation_records (
    application_id  TEXT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    idem_key        TEXT NOT NULL,
    endpoint        TEXT NOT NULL,
    body_hash       BYTEA NOT NULL,
    state           TEXT NOT NULL CHECK (state IN ('started','completed','unknown')),
    response_status INTEGER,
    content_type    TEXT NOT NULL DEFAULT '',
    response_body   BYTEA,
    replayable      BOOLEAN NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (application_id, idem_key)
);
CREATE INDEX IF NOT EXISTS operation_records_expiry_idx ON operation_records (expires_at);

-- +goose Down
DROP TABLE IF EXISTS operation_records;
