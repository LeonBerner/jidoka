-- +goose Up
-- A job's trace ID: 32 hex digits the jobs store makes when it creates a job while tracing is on
-- (ADR 0011). A job made while tracing is off, or before this column, has an empty one and is
-- never traced. A job event's snapshot written before this column has no trace_id either, which
-- reads back as the same empty text, so no stored snapshot needs rewriting.
ALTER TABLE jobs ADD COLUMN trace_id TEXT NOT NULL DEFAULT '';
