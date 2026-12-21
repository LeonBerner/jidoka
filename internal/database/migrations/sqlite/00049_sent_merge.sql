-- +goose Up

-- sent_merge is a merge that a person sent from Jidoka, as JSON, until Jidoka knows that it landed.
-- The forge can merge a pull request and lose its answer, so the merge still counts as theirs. It is
-- empty otherwise.
ALTER TABLE jobs ADD COLUMN sent_merge TEXT NOT NULL DEFAULT '';
