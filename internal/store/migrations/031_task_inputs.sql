-- +goose Up
CREATE TABLE task_inputs (
  id           bigserial PRIMARY KEY,
  task_id      text NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  text         text NOT NULL,
  delivered_at timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX task_inputs_pending ON task_inputs(task_id, id) WHERE delivered_at IS NULL;

-- +goose Down
DROP TABLE task_inputs;
