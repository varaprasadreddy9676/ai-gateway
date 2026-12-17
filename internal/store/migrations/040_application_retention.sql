-- +goose Up
ALTER TABLE applications
    ADD COLUMN IF NOT EXISTS task_retention_hours integer,
    ADD COLUMN IF NOT EXISTS request_retention_hours integer,
    ADD COLUMN IF NOT EXISTS file_retention_hours integer;

ALTER TABLE applications
    ADD CONSTRAINT applications_task_retention_hours_check
        CHECK (task_retention_hours IS NULL OR (task_retention_hours >= 0 AND task_retention_hours <= 87600)),
    ADD CONSTRAINT applications_request_retention_hours_check
        CHECK (request_retention_hours IS NULL OR (request_retention_hours >= 0 AND request_retention_hours <= 87600)),
    ADD CONSTRAINT applications_file_retention_hours_check
        CHECK (file_retention_hours IS NULL OR (file_retention_hours >= 0 AND file_retention_hours <= 87600));

COMMENT ON COLUMN applications.task_retention_hours IS
    'Per-app history retention in hours; NULL inherits GW_TASK_RETENTION, 0 keeps tasks forever.';
COMMENT ON COLUMN applications.request_retention_hours IS
    'Per-app request retention in hours; NULL inherits GW_REQUEST_RETENTION, 0 keeps requests forever.';
COMMENT ON COLUMN applications.file_retention_hours IS
    'Per-app file retention in hours; NULL inherits GW_FILE_RETENTION, 0 keeps files forever.';

-- +goose Down
ALTER TABLE applications
    DROP CONSTRAINT IF EXISTS applications_file_retention_hours_check,
    DROP CONSTRAINT IF EXISTS applications_request_retention_hours_check,
    DROP CONSTRAINT IF EXISTS applications_task_retention_hours_check,
    DROP COLUMN IF EXISTS file_retention_hours,
    DROP COLUMN IF EXISTS request_retention_hours,
    DROP COLUMN IF EXISTS task_retention_hours;
