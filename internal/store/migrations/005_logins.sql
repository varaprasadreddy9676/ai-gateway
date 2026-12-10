-- +goose Up
ALTER TABLE accounts ADD COLUMN secret_enc bytea;
ALTER TABLE accounts ADD COLUMN login_expires_at timestamptz;
CREATE TABLE login_sessions (
    id text PRIMARY KEY,
    account_id text NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    status text NOT NULL CHECK(status IN ('pending','waiting_for_user','succeeded','failed','cancelled','expired')),
    verification_url text,
    user_code text,
    output text NOT NULL DEFAULT '',
    container_id text,
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);
CREATE INDEX login_sessions_account_active ON login_sessions(account_id) WHERE status IN ('pending','waiting_for_user');
-- +goose Down
DROP TABLE login_sessions;
ALTER TABLE accounts DROP COLUMN login_expires_at;
ALTER TABLE accounts DROP COLUMN secret_enc;
