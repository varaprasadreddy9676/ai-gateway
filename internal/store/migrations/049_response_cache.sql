-- +goose Up
-- Opt-in response reuse (issue #40). Off by default (ttl 0). Separate from provider prompt-cache accounting.
ALTER TABLE applications ADD COLUMN IF NOT EXISTS response_cache_ttl_seconds INTEGER NOT NULL DEFAULT 0;
CREATE TABLE response_cache (
    application_id TEXT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    profile TEXT NOT NULL,
    response BYTEA NOT NULL,
    saved_input_tokens BIGINT NOT NULL DEFAULT 0,
    saved_output_tokens BIGINT NOT NULL DEFAULT 0,
    size_bytes INTEGER NOT NULL,
    hits BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (application_id, key)
);
CREATE INDEX response_cache_expiry_idx ON response_cache (expires_at);

-- +goose Down
DROP TABLE response_cache;
ALTER TABLE applications DROP COLUMN IF EXISTS response_cache_ttl_seconds;
