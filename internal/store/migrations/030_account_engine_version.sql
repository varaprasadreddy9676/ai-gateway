-- +goose Up
ALTER TABLE accounts ADD COLUMN engine_version text;

-- +goose Down
ALTER TABLE accounts DROP COLUMN engine_version;
