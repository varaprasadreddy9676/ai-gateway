-- +goose Up
ALTER TABLE login_sessions DROP CONSTRAINT login_sessions_status_check;
ALTER TABLE login_sessions ADD CONSTRAINT login_sessions_status_check CHECK(status IN ('requested','pending','waiting_for_user','succeeded','failed','cancelled','expired'));
ALTER TABLE login_sessions ADD COLUMN cancel_requested boolean NOT NULL DEFAULT false;
DROP INDEX login_sessions_account_active;
CREATE INDEX login_sessions_account_active ON login_sessions(account_id) WHERE status IN ('requested','pending','waiting_for_user');
CREATE TABLE login_inputs (
    id bigserial PRIMARY KEY,
    session_id text NOT NULL REFERENCES login_sessions(id) ON DELETE CASCADE,
    text text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    delivered_at timestamptz
);
CREATE INDEX login_inputs_pending ON login_inputs(session_id,id) WHERE delivered_at IS NULL;
CREATE TABLE account_jobs (
    account_id text PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK(kind IN ('check','logout')),
    status text NOT NULL CHECK(status IN ('requested','running','done','failed')),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE services_heartbeat (
    name text PRIMARY KEY,
    version text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    last_seen timestamptz NOT NULL,
    detail text NOT NULL DEFAULT ''
);
CREATE TABLE engine_versions (
    engine text PRIMARY KEY,
    installed boolean NOT NULL,
    version text NOT NULL DEFAULT '',
    checked_at timestamptz NOT NULL
);
CREATE TABLE engine_refresh (
    id smallint PRIMARY KEY CHECK(id=1),
    requested boolean NOT NULL DEFAULT false,
    refreshed_at timestamptz
);
INSERT INTO engine_refresh(id) VALUES(1);

-- +goose Down
DROP TABLE engine_refresh;
DROP TABLE engine_versions;
DROP TABLE services_heartbeat;
DROP TABLE account_jobs;
DROP TABLE login_inputs;
DROP INDEX login_sessions_account_active;
CREATE INDEX login_sessions_account_active ON login_sessions(account_id) WHERE status IN ('pending','waiting_for_user');
ALTER TABLE login_sessions DROP COLUMN cancel_requested;
ALTER TABLE login_sessions DROP CONSTRAINT login_sessions_status_check;
ALTER TABLE login_sessions ADD CONSTRAINT login_sessions_status_check CHECK(status IN ('pending','waiting_for_user','succeeded','failed','cancelled','expired'));
