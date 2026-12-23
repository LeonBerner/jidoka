-- +goose Up

DROP INDEX job_events_with_snapshot;
ALTER TABLE job_events DROP COLUMN job;
