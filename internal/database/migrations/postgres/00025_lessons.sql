-- +goose Up
-- Lessons: what people kept correcting on merged jobs, kept between lessons passes. A
-- lesson's scope is the one repository its evidence comes from, or '' when it is shared.
-- proposed_in is the lessons job whose pull request carries it, or last carried it.
CREATE TABLE lessons (
  id TEXT PRIMARY KEY,
  statement TEXT NOT NULL,
  change TEXT NOT NULL,
  state TEXT NOT NULL,
  scope TEXT NOT NULL DEFAULT '',
  proposed_in TEXT NOT NULL DEFAULT '',
  proposed_jobs INTEGER NOT NULL DEFAULT 0,
  last_evidence_at TEXT NOT NULL,
  updated_at TEXT NOT NULL);
CREATE INDEX idx_lessons_state ON lessons(state);
-- One correction, or one struggle, on one merged job. id is the same each time the same
-- correction is read, so a job read twice adds nothing. lesson_id is '' until a pass puts
-- the evidence in a lesson.
CREATE TABLE lesson_evidence (
  id TEXT PRIMARY KEY,
  lesson_id TEXT NOT NULL DEFAULT '',
  job_id TEXT NOT NULL,
  repo TEXT NOT NULL,
  kind TEXT NOT NULL,
  author TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  pr_url TEXT NOT NULL DEFAULT '',
  quote TEXT NOT NULL,
  at TEXT NOT NULL);
CREATE INDEX idx_lesson_evidence_lesson ON lesson_evidence(lesson_id, at);
-- The merged jobs a lessons pass has read, each by the time it merged, so a job that is
-- run again and merges again is read again.
CREATE TABLE lesson_reads (
  job_id TEXT NOT NULL,
  merged_at TEXT NOT NULL,
  read_at TEXT NOT NULL,
  PRIMARY KEY (job_id, merged_at));
