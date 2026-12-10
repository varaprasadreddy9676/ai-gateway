-- +goose Up
-- A profile is also an agent preset: optional execution policy for CLI agents.
ALTER TABLE profiles ADD COLUMN policy jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE profiles DROP COLUMN policy;
