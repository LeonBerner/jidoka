-- +goose Up
ALTER TABLE runs RENAME COLUMN ticket_id TO job_id;
DROP INDEX runs_ticket_status;
CREATE INDEX runs_job_status ON runs(job_id, status);
