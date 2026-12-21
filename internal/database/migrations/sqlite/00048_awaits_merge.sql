-- +goose Up

-- awaits_merge is the job whose merge this job's merge waits for: the job that started it on_pr,
-- while its checks passed and that job has not merged yet. It is empty otherwise.
ALTER TABLE jobs ADD COLUMN awaits_merge TEXT NOT NULL DEFAULT '';
