-- +goose Up
-- A run's route is the route.json its agent left, as the runner reported it when the run ended:
-- JSON of runnerv1.Route, or NULL when the run left none.
ALTER TABLE runs ADD COLUMN route TEXT;
