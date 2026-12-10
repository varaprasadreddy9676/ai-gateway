-- +goose Up
CREATE TABLE account_models (
    account_id text NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    model text NOT NULL,
    label text NOT NULL,
    description text NOT NULL DEFAULT '',
    efforts jsonb NOT NULL DEFAULT '[]'::jsonb,
    default_effort text NOT NULL DEFAULT '',
    speeds jsonb NOT NULL DEFAULT '[]'::jsonb,
    visible boolean NOT NULL DEFAULT true,
    context_window integer,
    refreshed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(account_id, model)
);
CREATE TABLE account_model_refresh (
    account_id text PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    refreshed_at timestamptz,
    last_error text NOT NULL DEFAULT ''
);
ALTER TABLE account_jobs DROP CONSTRAINT account_jobs_kind_check;
ALTER TABLE account_jobs ADD CONSTRAINT account_jobs_kind_check CHECK(kind IN ('check','logout','models'));
ALTER TABLE profile_targets ADD COLUMN effort text NOT NULL DEFAULT '';
ALTER TABLE profile_targets ADD COLUMN speed text NOT NULL DEFAULT 'standard' CHECK(speed IN ('standard','fast'));
ALTER TABLE profile_targets ADD COLUMN allow_custom_model boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE profile_targets DROP COLUMN allow_custom_model;
ALTER TABLE profile_targets DROP COLUMN speed;
ALTER TABLE profile_targets DROP COLUMN effort;
DELETE FROM account_jobs WHERE kind='models';
ALTER TABLE account_jobs DROP CONSTRAINT account_jobs_kind_check;
ALTER TABLE account_jobs ADD CONSTRAINT account_jobs_kind_check CHECK(kind IN ('check','logout'));
DROP TABLE account_models;
DROP TABLE account_model_refresh;
