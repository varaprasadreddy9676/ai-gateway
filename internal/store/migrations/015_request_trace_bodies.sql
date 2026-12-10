-- +goose Up
ALTER TABLE tasks ADD COLUMN client_request_id text;
ALTER TABLE requests ADD COLUMN request_body jsonb;
ALTER TABLE requests ADD COLUMN response_body jsonb;

-- +goose Down
ALTER TABLE requests DROP COLUMN response_body;
ALTER TABLE requests DROP COLUMN request_body;
ALTER TABLE tasks DROP COLUMN client_request_id;
