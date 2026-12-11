-- +goose Up
ALTER TABLE account_models
    ADD COLUMN IF NOT EXISTS max_output INTEGER,
    ADD COLUMN IF NOT EXISTS tools BOOLEAN,
    ADD COLUMN IF NOT EXISTS vision BOOLEAN,
    ADD COLUMN IF NOT EXISTS structured_output BOOLEAN;

ALTER TABLE profiles
    ADD COLUMN IF NOT EXISTS required_capabilities JSONB NOT NULL DEFAULT '[]'::jsonb;
