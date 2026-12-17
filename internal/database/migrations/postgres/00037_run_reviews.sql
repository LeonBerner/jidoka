-- +goose Up

-- reviews are the reviews the run's steps left in review.json, as the runner reported them when the
-- run ended: JSON of []runnerv1.Review, oldest first, or NULL when the run left none.
ALTER TABLE runs ADD COLUMN reviews TEXT;
