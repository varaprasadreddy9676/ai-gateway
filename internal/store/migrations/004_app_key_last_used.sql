-- +goose Up
ALTER TABLE app_keys ADD COLUMN last_used_at timestamptz;

-- +goose Down
ALTER TABLE app_keys DROP COLUMN last_used_at;
