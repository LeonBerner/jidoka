-- +goose Up
-- A project's max_running_jobs is how many of its jobs may hold a place at once, and NULL lets
-- any number. It is set for a project added in the web app; config.yaml sets it for the
-- projects it lists. A job's holds_place is 1 from when a runner claims its run until the job
-- stops working or waiting at a gate, and 0 otherwise. A job event's snapshot written before
-- this column reads back as 0, its default, so no stored snapshot needs rewriting.
ALTER TABLE projects ADD COLUMN max_running_jobs INTEGER;
ALTER TABLE jobs ADD COLUMN holds_place INTEGER NOT NULL DEFAULT 0;
-- A claim counts the places of one project, so the jobs that hold one are indexed by it.
CREATE INDEX idx_jobs_places ON jobs(LOWER(repo)) WHERE holds_place = 1;
