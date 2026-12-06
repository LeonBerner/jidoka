-- +goose Up
-- Each job event carries the job it left: the job's row and its human touches as JSON
-- text, which both engines store alike. The last snapshot of a job's log is what the
-- board, the job page and the stats read, so those tables can be rebuilt from the log.
-- An event written before this column has an empty snapshot.
ALTER TABLE job_events ADD COLUMN job TEXT NOT NULL DEFAULT '';
