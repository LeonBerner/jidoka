-- +goose Up
-- A job's replied is 1 from when a person replies to it until a run that reads the reply
-- starts, or the job's turn ends, and 0 otherwise. A job event's snapshot written before this
-- column reads back as 0, its default, so no stored snapshot needs rewriting.
ALTER TABLE jobs ADD COLUMN replied INTEGER NOT NULL DEFAULT 0;
