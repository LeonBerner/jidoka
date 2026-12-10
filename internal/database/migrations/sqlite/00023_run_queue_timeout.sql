-- +goose Up
-- A run's queue_timeout_at is when it fails its job if no runner has claimed it by then, and
-- is NULL for a run that may wait for a runner without limit. A run is queued with it once and
-- it never changes, so a restart of the control plane neither resets nor loses it.
ALTER TABLE runs ADD COLUMN queue_timeout_at TEXT;
