-- +goose Up
ALTER TABLE applications
    ADD COLUMN IF NOT EXISTS budget_basis TEXT NOT NULL DEFAULT 'reported_only'
        CHECK (budget_basis IN ('reported_only', 'include_estimated'));

CREATE TABLE IF NOT EXISTS model_prices (
    id BIGSERIAL PRIMARY KEY,
    engine TEXT NOT NULL,
    model TEXT NOT NULL,
    input_micros_per_1m BIGINT NOT NULL DEFAULT 0 CHECK (input_micros_per_1m >= 0),
    output_micros_per_1m BIGINT NOT NULL DEFAULT 0 CHECK (output_micros_per_1m >= 0),
    cached_input_micros_per_1m BIGINT NOT NULL DEFAULT 0 CHECK (cached_input_micros_per_1m >= 0),
    reasoning_micros_per_1m BIGINT NOT NULL DEFAULT 0 CHECK (reasoning_micros_per_1m >= 0),
    effective_from TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS model_prices_lookup_idx ON model_prices (engine, model, effective_from DESC);

ALTER TABLE requests
    ADD COLUMN IF NOT EXISTS cached_input_tokens BIGINT,
    ADD COLUMN IF NOT EXISTS reasoning_tokens BIGINT,
    ADD COLUMN IF NOT EXISTS cost_micros BIGINT,
    ADD COLUMN IF NOT EXISTS cost_basis TEXT NOT NULL DEFAULT 'unknown'
        CHECK (cost_basis IN ('provider_reported', 'computed', 'subscription', 'unknown')),
    ADD COLUMN IF NOT EXISTS usage_source TEXT NOT NULL DEFAULT 'none'
        CHECK (usage_source IN ('provider_event', 'cli_event', 'estimate', 'none')),
    ADD COLUMN IF NOT EXISTS reported_at TIMESTAMPTZ;

UPDATE requests
SET
    cached_input_tokens = COALESCE(cached_input_tokens, cached_read_tokens),
    cost_micros = ROUND(cost_usd * 1000000)::bigint,
    cost_basis = 'provider_reported',
    usage_source = 'provider_event'
WHERE cost_usd IS NOT NULL AND cost_micros IS NULL;
