-- +goose Up
CREATE UNIQUE INDEX requests_task_id_unique ON requests(task_id) WHERE task_id IS NOT NULL;

-- +goose Down
DROP INDEX requests_task_id_unique;
