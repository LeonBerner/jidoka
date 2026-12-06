-- +goose Up
-- The outbox: one row for every message Jidoka sends outside itself, written in the
-- transaction of the event that causes it. One worker delivers the rows. key is the
-- same on every write of the same effect, so a retried transaction adds no second row.
-- payload is JSON text whose shape belongs to the kind. A row ends when delivered_at
-- is set, and a row that was dropped keeps the last_error that dropped it.
CREATE TABLE outbox (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  job_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  key TEXT NOT NULL UNIQUE,
  payload TEXT NOT NULL,
  created_at TEXT NOT NULL,
  next_attempt_at TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  delivered_at TEXT);
CREATE INDEX idx_outbox_due ON outbox(kind, next_attempt_at) WHERE delivered_at IS NULL;
CREATE INDEX idx_outbox_job ON outbox(job_id, id);
