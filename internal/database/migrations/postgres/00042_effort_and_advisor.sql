-- +goose Up

-- effort is how hard the model thinks and advisor the model it may consult, where the job or the
-- automation sets them in place of its pipeline's. Both are empty when the pipeline's agents choose.
ALTER TABLE jobs ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN advisor TEXT NOT NULL DEFAULT '';
ALTER TABLE automations ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE automations ADD COLUMN advisor TEXT NOT NULL DEFAULT '';
