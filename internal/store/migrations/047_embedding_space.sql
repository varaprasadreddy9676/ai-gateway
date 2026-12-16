-- +goose Up
-- A versioned embedding space (model revision, dimension, normalization, encoding). A profile that
-- declares one only serves embeddings from targets that declare the same identifier (issue #31).
ALTER TABLE profiles ADD COLUMN IF NOT EXISTS embedding_space TEXT NOT NULL DEFAULT '';
ALTER TABLE profiles ADD COLUMN IF NOT EXISTS embedding_dimensions INTEGER NOT NULL DEFAULT 0;
ALTER TABLE profile_targets ADD COLUMN IF NOT EXISTS embedding_space TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE profile_targets DROP COLUMN IF EXISTS embedding_space;
ALTER TABLE profiles DROP COLUMN IF EXISTS embedding_dimensions;
ALTER TABLE profiles DROP COLUMN IF EXISTS embedding_space;
