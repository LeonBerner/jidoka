-- +goose Up

-- acts_for is who the job acts for, whose permission on the forge is checked when a run starts
-- and before Jidoka pushes or merges. gate_head is the commit the job's branch had when a person
-- approved its gate, which is what the approval covers.
ALTER TABLE jobs ADD COLUMN acts_for TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN gate_head TEXT NOT NULL DEFAULT '';
