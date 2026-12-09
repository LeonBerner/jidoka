-- +goose Up
-- The most a runner may claim: the labels and isolation of its first hello. A later hello may
-- name fewer labels or weaker isolation, never more, until an admin removes the runner.
-- A runner recorded before this keeps what it last said.
ALTER TABLE runners ADD COLUMN allowed_labels TEXT NOT NULL DEFAULT '';
ALTER TABLE runners ADD COLUMN allowed_isolation TEXT NOT NULL DEFAULT 'none';
UPDATE runners SET allowed_labels = labels, allowed_isolation = isolation;
