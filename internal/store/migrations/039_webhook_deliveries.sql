-- +goose Up
ALTER TABLE applications
    ADD COLUMN IF NOT EXISTS webhook_key_id TEXT NOT NULL DEFAULT 'k1',
    ADD COLUMN IF NOT EXISTS webhook_prev_secret_enc BYTEA,
    ADD COLUMN IF NOT EXISTS webhook_prev_key_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS webhook_secret_expires_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS webhook_deliveries (
    id BIGSERIAL PRIMARY KEY,
    application_id TEXT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    event TEXT NOT NULL,
    task_id TEXT,
    payload JSONB NOT NULL,
    payload_hash TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'delivering', 'retry', 'delivered', 'dead')),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ,
    last_status_code INTEGER,
    last_error TEXT NOT NULL DEFAULT '',
    response_snippet TEXT NOT NULL DEFAULT '',
    request_headers JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS webhook_deliveries_idem_idx
    ON webhook_deliveries (application_id, event, COALESCE(task_id, ''), payload_hash);

CREATE INDEX IF NOT EXISTS webhook_deliveries_app_idx
    ON webhook_deliveries (application_id, id DESC);

CREATE INDEX IF NOT EXISTS webhook_deliveries_retry_idx
    ON webhook_deliveries (status, next_attempt_at)
    WHERE status IN ('pending', 'retry');
