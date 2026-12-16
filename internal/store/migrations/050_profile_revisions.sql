-- +goose Up
-- Immutable profile history (issue #39). No foreign key: history outlives a deleted profile.
CREATE TABLE profile_revisions (
    profile_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    snapshot JSONB NOT NULL,
    actor TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (profile_id, revision)
);
-- Immutable: rows can be inserted and read, never changed.
-- +goose StatementBegin
CREATE FUNCTION profile_revisions_immutable() RETURNS trigger AS $$
BEGIN RAISE EXCEPTION 'profile revisions are immutable'; END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd
CREATE TRIGGER profile_revisions_no_update BEFORE UPDATE ON profile_revisions FOR EACH ROW EXECUTE FUNCTION profile_revisions_immutable();

-- +goose Down
DROP TRIGGER profile_revisions_no_update ON profile_revisions;
DROP FUNCTION profile_revisions_immutable();
DROP TABLE profile_revisions;
