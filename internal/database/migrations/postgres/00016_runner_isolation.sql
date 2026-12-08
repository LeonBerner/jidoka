-- +goose Up
-- How strongly each runner said it keeps a run from its host, by the level's name. A runner
-- recorded before this column isolates nothing until its next hello records it again.
ALTER TABLE runners ADD COLUMN isolation TEXT NOT NULL DEFAULT 'none';
