-- +goose Up
-- App-level payload retention (issue #20). NULL inherits the operator ceiling GW_PAYLOAD_RETENTION_MAX.
-- 0 means metadata only: no prompt or response content is stored for synchronous requests and
-- durable tasks are refused because they need stored input.
ALTER TABLE applications ADD COLUMN IF NOT EXISTS payload_retention_seconds INTEGER CHECK (payload_retention_seconds >= 0);
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS payload_scrubbed_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS tasks_payload_scrub_idx ON tasks (finished_at) WHERE payload_scrubbed_at IS NULL AND finished_at IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS tasks_payload_scrub_idx;
ALTER TABLE tasks DROP COLUMN IF EXISTS payload_scrubbed_at;
ALTER TABLE applications DROP COLUMN IF EXISTS payload_retention_seconds;
