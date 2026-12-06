-- +goose Up
-- The tickets table holds jobs, and a preset is a pipeline. Renaming a table
-- keeps the names of its indexes, constraints and identity sequences, so each
-- is renamed to match.
ALTER TABLE tickets RENAME TO jobs;
ALTER TABLE ticket_entries RENAME TO job_entries;

ALTER TABLE jobs RENAME COLUMN parent_ticket_id TO parent_job_id;
ALTER TABLE job_entries RENAME COLUMN ticket_id TO job_id;
ALTER TABLE human_touches RENAME COLUMN ticket_id TO job_id;
ALTER TABLE tracker_reports RENAME COLUMN ticket_id TO job_id;
ALTER TABLE pending_triggers RENAME COLUMN parent_ticket_id TO parent_job_id;
ALTER TABLE pending_triggers RENAME COLUMN preset TO pipeline;
ALTER TABLE automations RENAME COLUMN preset TO pipeline;

ALTER TABLE jobs RENAME CONSTRAINT tickets_pkey TO jobs_pkey;
ALTER TABLE job_entries RENAME CONSTRAINT ticket_entries_pkey TO job_entries_pkey;
ALTER TABLE job_entries RENAME CONSTRAINT ticket_entries_source_key_key TO job_entries_source_key_key;
ALTER SEQUENCE tickets_seq_seq RENAME TO jobs_seq_seq;
ALTER SEQUENCE ticket_entries_id_seq RENAME TO job_entries_id_seq;

ALTER INDEX one_active_ticket_per_issue RENAME TO one_active_job_per_issue;
ALTER INDEX one_active_ticket_per_schedule RENAME TO one_active_job_per_schedule;
ALTER INDEX tickets_created_at RENAME TO jobs_created_at;
ALTER INDEX tickets_updated_at RENAME TO jobs_updated_at;
ALTER INDEX idx_tickets_seq RENAME TO idx_jobs_seq;
ALTER INDEX idx_tickets_source_seq RENAME TO idx_jobs_source_seq;
ALTER INDEX idx_tickets_parent RENAME TO idx_jobs_parent;
ALTER INDEX ticket_entries_ticket RENAME TO job_entries_job;
ALTER INDEX human_touches_ticket RENAME TO human_touches_job;
