-- +goose Up
-- Units, a stable logical request id and a de-duplication key for usage records (issue #19).
ALTER TABLE requests
    ADD COLUMN IF NOT EXISTS units BIGINT,
    ADD COLUMN IF NOT EXISTS unit TEXT,
    ADD COLUMN IF NOT EXISTS logical_request_id TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS requests_attempt_dedupe_idx
    ON requests (logical_request_id, account_id, started_at) WHERE logical_request_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS requests_logical_idx ON requests (logical_request_id) WHERE logical_request_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS requests_logical_idx;
DROP INDEX IF EXISTS requests_attempt_dedupe_idx;
ALTER TABLE requests DROP COLUMN IF EXISTS logical_request_id, DROP COLUMN IF EXISTS unit, DROP COLUMN IF EXISTS units;
