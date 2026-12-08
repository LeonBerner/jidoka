-- +goose Up
-- How many times a job ran again after a lost runner and after a failed run since a person, or
-- PR Steward, last set it to work. PR Steward's own count stays in steward_retries. retry_at is
-- when the next run of a job that waits to retry may start, and NULL starts it at once. A job
-- event's snapshot written before these columns reads back as no retries and no time, which are
-- their defaults, so no stored snapshot needs rewriting.
ALTER TABLE jobs ADD COLUMN runner_lost_retries INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN run_failed_retries INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN retry_at TEXT;
