-- +goose Up

-- push_allowed is the findings that the person in push_allowed_by saw, as a JSON list.
ALTER TABLE jobs ADD COLUMN push_allowed TEXT NOT NULL DEFAULT '';
