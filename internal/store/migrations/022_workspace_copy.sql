-- +goose Up
-- Copy mode edits a task-owned copy of the workspace and returns a diff, so no host directory
-- is ever bind-mounted writable.
ALTER TABLE tasks ADD COLUMN workspace_copy boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE tasks DROP COLUMN workspace_copy;
