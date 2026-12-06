-- +goose Up
-- The outbox carries the linked-job triggers that pending_triggers held and the messages on
-- issues that job_entries.posted_at marked. A trigger or message not delivered before this
-- migration is not carried over.
DROP TABLE pending_triggers;
ALTER TABLE job_entries DROP COLUMN posted_at;
