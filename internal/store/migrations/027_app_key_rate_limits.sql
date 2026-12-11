-- +goose Up
ALTER TABLE app_keys ADD COLUMN rate_limit_per_minute integer NOT NULL DEFAULT 0;
CREATE TABLE app_key_windows (
  key_id       text NOT NULL REFERENCES app_keys(id) ON DELETE CASCADE,
  window_start timestamptz NOT NULL,
  count        integer NOT NULL,
  PRIMARY KEY (key_id, window_start)
);
CREATE INDEX app_key_windows_start ON app_key_windows(window_start);

-- +goose Down
DROP TABLE app_key_windows;
ALTER TABLE app_keys DROP COLUMN rate_limit_per_minute;
