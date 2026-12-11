-- +goose Up
CREATE TABLE IF NOT EXISTS admin_audit (
  id            bigserial PRIMARY KEY,
  at            timestamptz NOT NULL DEFAULT now(),
  actor         text NOT NULL,
  request_id    text NOT NULL,
  ip            text NOT NULL DEFAULT '',
  user_agent    text NOT NULL DEFAULT '',
  action        text NOT NULL,
  resource_type text NOT NULL,
  resource_id   text NOT NULL DEFAULT '',
  app_id        text NOT NULL DEFAULT '',
  status        text NOT NULL,
  error_type    text NOT NULL DEFAULT '',
  summary       text NOT NULL,
  before        jsonb,
  after         jsonb
);

CREATE INDEX IF NOT EXISTS admin_audit_at_idx ON admin_audit (at DESC, id DESC);
CREATE INDEX IF NOT EXISTS admin_audit_resource_idx ON admin_audit (resource_type, resource_id, at DESC);
CREATE INDEX IF NOT EXISTS admin_audit_app_idx ON admin_audit (app_id, at DESC);

-- +goose Down
DROP TABLE IF EXISTS admin_audit;
