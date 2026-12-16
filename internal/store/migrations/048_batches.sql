-- +goose Up
-- Durable asynchronous batches of model requests (issue #32).
CREATE TABLE batches (
    id TEXT PRIMARY KEY,
    application_id TEXT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    profile TEXT NOT NULL,
    endpoint TEXT NOT NULL DEFAULT 'chat',
    status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running','completed','cancelling','cancelled','expired')),
    parallelism INTEGER NOT NULL DEFAULT 4,
    correlation_id TEXT,
    cancel_requested BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX batches_app_idx ON batches (application_id, created_at DESC);

CREATE TABLE batch_items (
    batch_id TEXT NOT NULL REFERENCES batches(id) ON DELETE CASCADE,
    seq INTEGER NOT NULL,
    item_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','succeeded','failed','cancelled')),
    request JSONB,
    response JSONB,
    error JSONB,
    attempts INTEGER NOT NULL DEFAULT 0,
    lease_until TIMESTAMPTZ,
    input_tokens BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    finished_at TIMESTAMPTZ,
    PRIMARY KEY (batch_id, seq),
    UNIQUE (batch_id, item_id)
);
CREATE INDEX batch_items_claim_idx ON batch_items (status, lease_until) WHERE status IN ('queued','running');

CREATE TABLE batch_events (
    id BIGSERIAL PRIMARY KEY,
    batch_id TEXT NOT NULL REFERENCES batches(id) ON DELETE CASCADE,
    type TEXT NOT NULL,
    item_id TEXT,
    at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX batch_events_idx ON batch_events (batch_id, id);

-- +goose Down
DROP TABLE batch_events;
DROP TABLE batch_items;
DROP TABLE batches;
