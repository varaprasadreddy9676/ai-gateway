-- +goose Up
ALTER TABLE sessions ADD COLUMN profile text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE sessions ADD COLUMN turn_seq bigint NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN delete_requested boolean NOT NULL DEFAULT false;
ALTER TABLE tasks ADD COLUMN session_seq bigint;
UPDATE sessions SET last_used_at=COALESCE(last_used_at, now());
CREATE INDEX sessions_idle ON sessions(last_used_at);

-- +goose Down
DROP INDEX sessions_idle;
ALTER TABLE sessions DROP COLUMN created_at;
ALTER TABLE sessions DROP COLUMN turn_seq;
ALTER TABLE sessions DROP COLUMN delete_requested;
ALTER TABLE tasks DROP COLUMN session_seq;
ALTER TABLE sessions DROP COLUMN profile;
