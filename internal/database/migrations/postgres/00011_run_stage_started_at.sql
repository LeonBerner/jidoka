-- +goose Up
-- When each step of a run started, as the runner reported it. NULL for a step that never ran
-- and for a step stored before this column. The job's trace (ADR 0011) places the step's span
-- on its timeline with it.
ALTER TABLE run_stages ADD COLUMN started_at TEXT;
