-- +goose Up

-- home is the project's home repository, and empty when it has none. Like max_running_jobs, it is
-- set for a project added in the web app; config.yaml sets it for the projects it lists.
ALTER TABLE projects ADD COLUMN home TEXT NOT NULL DEFAULT '';
