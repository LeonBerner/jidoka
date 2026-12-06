-- +goose Up
-- The job event log: one row for every change to a job, written in the same
-- transaction as the change. seq counts a job's events 1, 2, 3 with no gap, and a
-- row is never updated. body is JSON text, which both engines store alike.
CREATE TABLE job_events (
  job_id TEXT NOT NULL,
  seq BIGINT NOT NULL,
  type TEXT NOT NULL,
  version INTEGER NOT NULL,
  body TEXT NOT NULL,
  actor TEXT NOT NULL,
  at TEXT NOT NULL,
  PRIMARY KEY (job_id, seq));
