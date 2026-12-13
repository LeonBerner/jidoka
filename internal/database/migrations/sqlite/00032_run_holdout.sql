-- +goose Up
-- A run's holdout is the holdout.json jidoka holdout left, as the runner reported it when the run
-- ended: JSON of runnerv1.Holdout. Only an eval job's merge gate run keeps one; any other run has NULL.
ALTER TABLE runs ADD COLUMN holdout TEXT;
