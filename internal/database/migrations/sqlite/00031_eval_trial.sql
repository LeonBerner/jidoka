-- +goose Up
-- Which of an eval's replays of the same job an eval job is, from 1, so an eval can replay each
-- job more than once and still start nothing twice. It is 0 for any other job. An eval job made
-- before this column reads back as 0 too.
ALTER TABLE jobs ADD COLUMN trial INTEGER NOT NULL DEFAULT 0;
