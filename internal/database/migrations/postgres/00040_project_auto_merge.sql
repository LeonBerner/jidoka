-- +goose Up

-- auto_merge is 1 when Jidoka may merge the project's pull requests, and 0 in observe mode, where
-- every project starts. Like home, it is set for a project added in the web app; config.yaml sets
-- it for the projects it lists.
ALTER TABLE projects ADD COLUMN auto_merge INTEGER NOT NULL DEFAULT 0;
