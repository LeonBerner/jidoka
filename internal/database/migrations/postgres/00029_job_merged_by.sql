-- +goose Up
-- A job's merged_by is who merged its pull request: jidoka for Jidoka's own merge, person for a
-- person merging from the web app, and empty for any other merge, such as one on the forge. A job
-- that merged before this column reads back as empty, its default, so insights counts none of
-- them as merged without a person. merged_by_name is the name of the person, when merged_by is person.
ALTER TABLE jobs ADD COLUMN merged_by TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN merged_by_name TEXT NOT NULL DEFAULT '';
