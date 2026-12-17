-- +goose Up
-- Versioned execution templates (issue #65). A published version is immutable.
CREATE TABLE execution_templates (
    id TEXT PRIMARY KEY,
    application_id TEXT NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (application_id, name)
);
CREATE TABLE execution_template_versions (
    template_id TEXT NOT NULL REFERENCES execution_templates(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published','retired')),
    profile TEXT NOT NULL,
    instructions TEXT NOT NULL,
    parameters JSONB NOT NULL DEFAULT '[]',
    output_schema JSONB,
    required_mounts TEXT[] NOT NULL DEFAULT '{}',
    digest TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ,
    PRIMARY KEY (template_id, version)
);
-- +goose StatementBegin
CREATE FUNCTION template_version_guard() RETURNS trigger AS $$
BEGIN
    IF OLD.status <> 'draft' AND (NEW.profile<>OLD.profile OR NEW.instructions<>OLD.instructions OR NEW.parameters<>OLD.parameters
        OR NEW.output_schema IS DISTINCT FROM OLD.output_schema OR NEW.required_mounts<>OLD.required_mounts OR NEW.digest<>OLD.digest) THEN
        RAISE EXCEPTION 'published template versions are immutable';
    END IF;
    IF OLD.status = 'retired' AND NEW.status <> 'retired' THEN
        RAISE EXCEPTION 'a retired template version cannot be revived';
    END IF;
    RETURN NEW;
END $$ LANGUAGE plpgsql;
-- +goose StatementEnd
CREATE TRIGGER template_version_guard BEFORE UPDATE ON execution_template_versions FOR EACH ROW EXECUTE FUNCTION template_version_guard();

-- +goose Down
DROP TRIGGER template_version_guard ON execution_template_versions;
DROP FUNCTION template_version_guard();
DROP TABLE execution_template_versions;
DROP TABLE execution_templates;
