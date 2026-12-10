-- +goose Up
-- budget_usd = 0 means no budget. Spend is the sum of requests.cost_usd for the current UTC
-- month. budget_alert_period records the month an alert was sent, so it fires once per month.
ALTER TABLE applications ADD COLUMN budget_usd numeric(12,4) NOT NULL DEFAULT 0 CHECK (budget_usd >= 0);
ALTER TABLE applications ADD COLUMN budget_alert_pct int NOT NULL DEFAULT 80 CHECK (budget_alert_pct BETWEEN 1 AND 100);
ALTER TABLE applications ADD COLUMN budget_alert_period date;
CREATE INDEX applications_budget ON applications(budget_usd) WHERE budget_usd > 0;

-- +goose Down
DROP INDEX applications_budget;
ALTER TABLE applications DROP COLUMN budget_alert_period;
ALTER TABLE applications DROP COLUMN budget_alert_pct;
ALTER TABLE applications DROP COLUMN budget_usd;
