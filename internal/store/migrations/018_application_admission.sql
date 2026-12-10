-- +goose Up
-- Per-application admission: 0 max_inflight means "use GW_APP_MAX_INFLIGHT" (0 = unlimited).
-- priority is the River job priority, 1 (highest) to 4 (lowest).
ALTER TABLE applications ADD COLUMN max_inflight int NOT NULL DEFAULT 0 CHECK (max_inflight >= 0);
ALTER TABLE applications ADD COLUMN priority int NOT NULL DEFAULT 2 CHECK (priority BETWEEN 1 AND 4);
ALTER TABLE tasks ADD COLUMN priority int NOT NULL DEFAULT 2;
CREATE INDEX tasks_application_active ON tasks(application_id) WHERE status IN ('queued','running');

-- +goose Down
DROP INDEX tasks_application_active;
ALTER TABLE tasks DROP COLUMN priority;
ALTER TABLE applications DROP COLUMN priority;
ALTER TABLE applications DROP COLUMN max_inflight;
