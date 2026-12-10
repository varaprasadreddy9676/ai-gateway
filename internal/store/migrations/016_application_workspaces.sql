-- +goose Up
ALTER TABLE applications ADD COLUMN allow_workspaces boolean NOT NULL DEFAULT false;
ALTER TABLE tasks ADD COLUMN workspace text;

-- +goose Down
ALTER TABLE tasks DROP COLUMN IF EXISTS workspace;
ALTER TABLE applications DROP COLUMN IF EXISTS allow_workspaces;
