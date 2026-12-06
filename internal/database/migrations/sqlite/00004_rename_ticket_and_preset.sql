-- +goose Up
-- The tickets table holds jobs, and a preset is a pipeline. SQLite rewrites the
-- indexes, the triggers and the references to a renamed table or column itself.
-- It cannot rename an index or a trigger, so those are dropped and made again.
ALTER TABLE tickets RENAME TO jobs;
ALTER TABLE ticket_entries RENAME TO job_entries;

ALTER TABLE jobs RENAME COLUMN parent_ticket_id TO parent_job_id;
ALTER TABLE job_entries RENAME COLUMN ticket_id TO job_id;
ALTER TABLE human_touches RENAME COLUMN ticket_id TO job_id;
ALTER TABLE tracker_reports RENAME COLUMN ticket_id TO job_id;
ALTER TABLE pending_triggers RENAME COLUMN parent_ticket_id TO parent_job_id;
ALTER TABLE pending_triggers RENAME COLUMN preset TO pipeline;
ALTER TABLE automations RENAME COLUMN preset TO pipeline;

DROP INDEX one_active_ticket_per_issue;
DROP INDEX one_active_ticket_per_schedule;
DROP INDEX tickets_created_at;
DROP INDEX tickets_updated_at;
DROP INDEX idx_tickets_seq;
DROP INDEX idx_tickets_source_seq;
DROP INDEX idx_tickets_parent;
DROP INDEX ticket_entries_ticket;
DROP INDEX human_touches_ticket;
CREATE UNIQUE INDEX one_active_job_per_issue ON jobs(repo, issue_number)
  WHERE issue_number IS NOT NULL AND state IN ('working','waiting','needs_you','pr_ready');
CREATE UNIQUE INDEX one_active_job_per_schedule ON jobs(source)
  WHERE source LIKE 'schedule:%' AND state IN ('working','waiting');
CREATE INDEX jobs_created_at ON jobs(created_at DESC, id DESC);
CREATE INDEX jobs_updated_at ON jobs(updated_at DESC, id DESC);
CREATE INDEX idx_jobs_seq ON jobs(seq DESC);
CREATE INDEX idx_jobs_source_seq ON jobs(source, seq DESC);
CREATE INDEX idx_jobs_parent ON jobs(parent_job_id) WHERE parent_job_id <> '';
CREATE INDEX job_entries_job ON job_entries(job_id, id);
CREATE INDEX human_touches_job ON human_touches(job_id, at);

DROP TRIGGER number_tickets_seq;
-- +goose StatementBegin
CREATE TRIGGER number_jobs_seq AFTER INSERT ON jobs BEGIN
  UPDATE jobs SET seq = (SELECT MAX(seq) FROM jobs) + 1 WHERE rowid = NEW.rowid;
END;
-- +goose StatementEnd
