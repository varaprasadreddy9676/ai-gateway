-- +goose Up
-- A session can pin the workspace it converses over, so later turns inherit it without the
-- caller repeating the path (and cannot silently switch to a different checkout).
ALTER TABLE sessions ADD COLUMN workspace text;
ALTER TABLE sessions ADD COLUMN workspace_writable boolean NOT NULL DEFAULT false;
ALTER TABLE sessions ADD COLUMN workspace_copy boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE sessions DROP COLUMN workspace_copy;
ALTER TABLE sessions DROP COLUMN workspace_writable;
ALTER TABLE sessions DROP COLUMN workspace;
