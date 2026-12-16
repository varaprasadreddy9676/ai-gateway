-- +goose Up
-- Opaque, application-scoped correlation id shared by independent calls of one workflow (issue #29).
ALTER TABLE requests ADD COLUMN IF NOT EXISTS correlation_id TEXT;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS correlation_id TEXT;
CREATE INDEX IF NOT EXISTS requests_correlation_idx ON requests (application_id, correlation_id) WHERE correlation_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS tasks_correlation_idx ON tasks (application_id, correlation_id) WHERE correlation_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS tasks_correlation_idx;
DROP INDEX IF EXISTS requests_correlation_idx;
ALTER TABLE tasks DROP COLUMN IF EXISTS correlation_id;
ALTER TABLE requests DROP COLUMN IF EXISTS correlation_id;
