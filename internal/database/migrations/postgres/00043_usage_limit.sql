-- +goose Up

-- usage_limit_retries counts how many times a job waited for a harness's usage limit to reset.
-- usage_limit is the usage limit the job waits out until retry_at, as JSON: the harness, as
-- people read it, and when the limit resets. It is empty when the job waits for no usage limit.
ALTER TABLE jobs ADD COLUMN usage_limit_retries INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN usage_limit TEXT NOT NULL DEFAULT '';
