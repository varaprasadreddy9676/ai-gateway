-- +goose Up
-- Execution-mode routing policy (issue #21). Existing profiles stay 'mixed' (legacy behaviour);
-- the console and API flag them so operators can choose model_only or agent_only explicitly.
ALTER TABLE profiles ADD COLUMN IF NOT EXISTS routing_mode TEXT NOT NULL DEFAULT 'mixed' CHECK (routing_mode IN ('model_only','agent_only','mixed'));
-- Application-level restriction: 'any' permits what the profile permits; the other values narrow it.
ALTER TABLE applications ADD COLUMN IF NOT EXISTS execution_modes TEXT NOT NULL DEFAULT 'any' CHECK (execution_modes IN ('any','model_only','agent_only'));

-- +goose Down
ALTER TABLE applications DROP COLUMN IF EXISTS execution_modes;
ALTER TABLE profiles DROP COLUMN IF EXISTS routing_mode;
