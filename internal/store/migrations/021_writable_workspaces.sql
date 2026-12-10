-- +goose Up
-- Writable workspace mounts are opt-in per application, and the worker only resolves them under
-- GW_WORKSPACE_RW_ROOT so a writable mount can never point at the read-only root.
ALTER TABLE applications ADD COLUMN allow_workspace_writes boolean NOT NULL DEFAULT false;
ALTER TABLE tasks ADD COLUMN workspace_writable boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE tasks DROP COLUMN workspace_writable;
ALTER TABLE applications DROP COLUMN allow_workspace_writes;
