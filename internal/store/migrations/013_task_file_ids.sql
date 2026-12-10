-- +goose Up
ALTER TABLE tasks ADD COLUMN file_ids text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE tasks DROP COLUMN file_ids;
