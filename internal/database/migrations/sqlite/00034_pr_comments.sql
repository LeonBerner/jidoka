-- +goose Up

-- pr_read_through is when the last comment on a pull request that the job acted on was posted,
-- and NULL when it acted on none. review_retries counts how many times PR Steward ran the job
-- again for a review bot since a person last did, and one more once the job said they are used up.
ALTER TABLE jobs ADD COLUMN pr_read_through TEXT;
ALTER TABLE jobs ADD COLUMN review_retries INTEGER NOT NULL DEFAULT 0;
