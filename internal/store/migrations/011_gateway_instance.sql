-- +goose Up
-- One random ID per gateway database. Task containers carry it as the gw.instance label,
-- so a worker only cleans up its own containers when several gateways share a Docker host.
CREATE TABLE gateway_instance (
  id text PRIMARY KEY,
  singleton boolean NOT NULL DEFAULT true UNIQUE CHECK (singleton)
);
INSERT INTO gateway_instance(id) VALUES (md5(random()::text || clock_timestamp()::text));

-- +goose Down
DROP TABLE gateway_instance;
