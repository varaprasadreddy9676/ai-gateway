-- +goose Up
ALTER TABLE requests ADD COLUMN cached_read_tokens bigint;
ALTER TABLE requests ADD COLUMN cached_write_tokens bigint;
CREATE INDEX requests_profile_started_at ON requests(profile, started_at DESC, id DESC);

-- +goose Down
DROP INDEX requests_profile_started_at;
ALTER TABLE requests DROP COLUMN cached_write_tokens;
ALTER TABLE requests DROP COLUMN cached_read_tokens;
