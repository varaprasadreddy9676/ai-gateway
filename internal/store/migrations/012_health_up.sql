-- +goose Up
-- Account health uses one word for a working account: 'up'. Task success used to write 'healthy'.
UPDATE accounts SET health = 'up' WHERE health = 'healthy';

-- +goose Down
SELECT 1;
