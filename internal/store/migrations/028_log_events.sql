-- +goose Up
CREATE TABLE log_events (
  id      bigserial PRIMARY KEY,
  at      timestamptz NOT NULL DEFAULT now(),
  level   text NOT NULL,
  service text NOT NULL,
  message text NOT NULL,
  attrs   jsonb
);
CREATE INDEX log_events_at ON log_events(at DESC, id DESC);
CREATE INDEX log_events_service_level ON log_events(service, level, id DESC);

-- +goose Down
DROP TABLE log_events;
