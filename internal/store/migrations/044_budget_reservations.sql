-- +goose Up
-- Budget reservations (issue #23): spend is reserved before dispatch so concurrent requests cannot
-- both spend the same remaining balance. A reservation counts until it is settled or released,
-- its task finishes, or it expires (so a crash never blocks an application forever).
CREATE TABLE IF NOT EXISTS budget_reservations (
    id             BIGSERIAL PRIMARY KEY,
    application_id TEXT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    task_id        TEXT,
    micros         BIGINT NOT NULL CHECK (micros >= 0),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at     TIMESTAMPTZ NOT NULL,
    settled_at     TIMESTAMPTZ,
    released_at    TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS budget_reservations_open_idx ON budget_reservations (application_id) WHERE settled_at IS NULL AND released_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS budget_reservations;
