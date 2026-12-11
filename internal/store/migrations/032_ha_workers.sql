-- +goose Up
ALTER TABLE login_sessions ADD COLUMN IF NOT EXISTS owner_worker text NOT NULL DEFAULT '';
ALTER TABLE login_sessions ADD COLUMN IF NOT EXISTS lease_until timestamptz;
ALTER TABLE login_sessions ADD COLUMN IF NOT EXISTS owner_heartbeat timestamptz;

CREATE INDEX IF NOT EXISTS login_sessions_lease_idx
  ON login_sessions (lease_until)
  WHERE status IN ('pending', 'waiting_for_user');

CREATE TABLE IF NOT EXISTS worker_heartbeats (
  worker_id     text PRIMARY KEY,
  role          text NOT NULL DEFAULT 'all',
  version       text NOT NULL DEFAULT '',
  started_at    timestamptz NOT NULL,
  last_seen     timestamptz NOT NULL,
  leader        boolean NOT NULL DEFAULT false,
  running_tasks integer NOT NULL DEFAULT 0,
  detail        text NOT NULL DEFAULT 'online'
);

CREATE INDEX IF NOT EXISTS worker_heartbeats_seen_idx ON worker_heartbeats (last_seen DESC);

-- +goose Down
DROP TABLE IF EXISTS worker_heartbeats;
DROP INDEX IF EXISTS login_sessions_lease_idx;
ALTER TABLE login_sessions DROP COLUMN IF EXISTS owner_heartbeat;
ALTER TABLE login_sessions DROP COLUMN IF EXISTS lease_until;
ALTER TABLE login_sessions DROP COLUMN IF EXISTS owner_worker;
