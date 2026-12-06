-- +goose Up
ALTER TABLE runs RENAME COLUMN ticket_id TO job_id;
ALTER INDEX runs_ticket_status RENAME TO runs_job_status;
