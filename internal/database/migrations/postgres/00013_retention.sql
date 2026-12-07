-- +goose Up
-- Whether retention has compacted a finished run's output, so that each step's output is one
-- event of at most 16 KiB. A run is compacted once. The index holds the runs still to compact,
-- so the retention job finds them without reading any run's events.
ALTER TABLE runs ADD COLUMN output_compacted INTEGER NOT NULL DEFAULT 0;
CREATE INDEX runs_output_to_compact ON runs(ended_at) WHERE output_compacted = 0;
-- The job events that still hold a snapshot. Retention empties the snapshot of every event but
-- the newest of its job once it is old, and finds them through this index without reading the
-- whole log.
CREATE INDEX job_events_with_snapshot ON job_events(at) WHERE job <> '';
