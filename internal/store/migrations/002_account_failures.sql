-- +goose Up
ALTER TABLE accounts ADD COLUMN failure_streak int NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE accounts DROP COLUMN failure_streak;
