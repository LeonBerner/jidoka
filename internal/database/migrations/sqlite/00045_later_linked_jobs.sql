-- +goose Up

-- later_jobs holds the linked jobs a job starts when its pull request opens or merges, as JSON, when
-- the plan that started it listed some. It is empty for every other job.
ALTER TABLE jobs ADD COLUMN later_jobs TEXT NOT NULL DEFAULT '';
