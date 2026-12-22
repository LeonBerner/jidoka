-- +goose Up

-- What scorer jobs said about merged changes, one row for each scorer job. job_id is the scored
-- job, and repo and pipeline are that job's. model is the scorer's, or '' when its harness chose.
CREATE TABLE scores (
  scorer_job_id TEXT PRIMARY KEY,
  job_id TEXT NOT NULL,
  repo TEXT NOT NULL,
  pipeline TEXT NOT NULL,
  model TEXT NOT NULL DEFAULT '',
  score INTEGER NOT NULL,
  summary TEXT NOT NULL,
  scored_at TEXT NOT NULL);
CREATE INDEX idx_scores_scored_at ON scores(scored_at);
