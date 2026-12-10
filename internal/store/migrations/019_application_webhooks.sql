-- +goose Up
-- Webhook targets are configured per application. The signing secret is encrypted at rest like
-- account credentials; NULL means no webhook is configured.
ALTER TABLE applications ADD COLUMN webhook_url text;
ALTER TABLE applications ADD COLUMN webhook_secret_enc bytea;

-- +goose Down
ALTER TABLE applications DROP COLUMN webhook_secret_enc;
ALTER TABLE applications DROP COLUMN webhook_url;
