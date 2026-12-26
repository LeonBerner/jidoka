-- +goose Up

-- gate_run is the run that paused at the gate where the job waits, or '' when it does not wait. A
-- decision that names a run counts only while the job waits at the gate of that run.
ALTER TABLE jobs ADD COLUMN gate_run TEXT NOT NULL DEFAULT '';
