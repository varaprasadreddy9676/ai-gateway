-- +goose Up
CREATE INDEX IF NOT EXISTS tasks_created_status_idx ON tasks (created_at, status);
CREATE INDEX IF NOT EXISTS tasks_finished_status_idx ON tasks (finished_at, status);
CREATE INDEX IF NOT EXISTS requests_started_status_idx ON requests (started_at DESC, status);

-- +goose Down
DROP INDEX IF EXISTS requests_started_status_idx;
DROP INDEX IF EXISTS tasks_finished_status_idx;
DROP INDEX IF EXISTS tasks_created_status_idx;
