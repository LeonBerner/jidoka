-- +goose Up

-- home_repo is the project's home repository as the run read it, and home_sha the commit it got.
-- Both are empty for a run that got none.
ALTER TABLE runs ADD COLUMN home_repo TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN home_sha TEXT NOT NULL DEFAULT '';
