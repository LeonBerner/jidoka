-- +goose Up

-- spent_tokens and spent_usd are what a job's runs have spent since it was created, or since a
-- person last replied or ran it again, which its budget caps. budget is the budget a person set
-- when they ran it again, as JSON, and over_budget the cap its last run went past while the job
-- is failed by it, as JSON. Both are empty otherwise.
ALTER TABLE jobs ADD COLUMN spent_tokens BIGINT NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN spent_usd DOUBLE PRECISION NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN budget TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN over_budget TEXT NOT NULL DEFAULT '';
