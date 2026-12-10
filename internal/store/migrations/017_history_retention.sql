-- +goose Up
-- Pruning a task must not be blocked by its usage row, and pruning a task must not lose the
-- usage row: detach the reference instead.
ALTER TABLE requests DROP CONSTRAINT IF EXISTS requests_task_id_fkey;
ALTER TABLE requests ADD CONSTRAINT requests_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE SET NULL;
CREATE INDEX tasks_finished_at ON tasks(finished_at) WHERE finished_at IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS tasks_finished_at;
ALTER TABLE requests DROP CONSTRAINT IF EXISTS requests_task_id_fkey;
ALTER TABLE requests ADD CONSTRAINT requests_task_id_fkey FOREIGN KEY (task_id) REFERENCES tasks(id);
