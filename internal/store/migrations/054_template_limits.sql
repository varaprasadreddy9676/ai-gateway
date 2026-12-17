-- +goose Up
-- Per-template limits (issue #65 follow-up). Part of the immutable definition once published.
ALTER TABLE execution_template_versions ADD COLUMN limits JSONB NOT NULL DEFAULT '{}';
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION template_version_guard() RETURNS trigger AS $$
BEGIN
    IF OLD.status <> 'draft' AND (NEW.profile<>OLD.profile OR NEW.instructions<>OLD.instructions OR NEW.parameters<>OLD.parameters
        OR NEW.output_schema IS DISTINCT FROM OLD.output_schema OR NEW.required_mounts<>OLD.required_mounts OR NEW.digest<>OLD.digest
        OR NEW.limits<>OLD.limits) THEN
        RAISE EXCEPTION 'published template versions are immutable';
    END IF;
    IF OLD.status = 'retired' AND NEW.status <> 'retired' THEN
        RAISE EXCEPTION 'a retired template version cannot be revived';
    END IF;
    RETURN NEW;
END $$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose Down
ALTER TABLE execution_template_versions DROP COLUMN limits;
