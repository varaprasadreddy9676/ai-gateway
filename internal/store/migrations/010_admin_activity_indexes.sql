-- +goose Up
CREATE INDEX tasks_created_at_desc ON tasks(created_at DESC,id DESC);
CREATE INDEX tasks_status_created_at_desc ON tasks(status,created_at DESC,id DESC);
CREATE INDEX requests_started_at_desc ON requests(started_at DESC,id DESC);
CREATE INDEX requests_application_started_at_desc ON requests(application_id,started_at DESC,id DESC);
CREATE INDEX requests_account_started_at_desc ON requests(account_id,started_at DESC,id DESC);
CREATE INDEX app_keys_application_id ON app_keys(application_id,id);

-- +goose Down
DROP INDEX app_keys_application_id;
DROP INDEX requests_account_started_at_desc;
DROP INDEX requests_application_started_at_desc;
DROP INDEX requests_started_at_desc;
DROP INDEX tasks_status_created_at_desc;
DROP INDEX tasks_created_at_desc;
