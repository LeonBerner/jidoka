-- +goose Up

-- fixing_check is the failed check a PR Steward run of the job was sent to fix, with the watch the
-- job kept when it failed, as JSON, while that run's turn lasts. It is empty otherwise.
ALTER TABLE jobs ADD COLUMN fixing_check TEXT NOT NULL DEFAULT '';
