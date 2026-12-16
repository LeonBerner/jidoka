-- +goose Up

-- push_held is the push of the job's last run that the push guard held, as JSON: the step and
-- the findings. push_allowed_by is who let it through, for the run that resumes from that step.
ALTER TABLE jobs ADD COLUMN push_held TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN push_allowed_by TEXT NOT NULL DEFAULT '';
