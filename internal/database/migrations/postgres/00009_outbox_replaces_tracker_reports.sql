-- +goose Up
-- The outbox carries what tracker_reports held: a row for each milestone the job's issue tracker is
-- told, written with the event that reaches it. A report not made before this migration is not carried over.
DROP TABLE tracker_reports;
