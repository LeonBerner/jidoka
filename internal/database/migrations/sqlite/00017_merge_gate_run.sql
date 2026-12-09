-- +goose Up
-- A job's merge_gate_head is the pull request head its next run, the merge gate run, checks
-- out and judges, and is empty when the next run is any other. A run's head_sha is that head
-- for a merge gate run, and empty for every other run. A job event's snapshot written before
-- these columns reads back as empty, which is their default, so no stored snapshot needs
-- rewriting.
ALTER TABLE jobs ADD COLUMN merge_gate_head TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN head_sha TEXT NOT NULL DEFAULT '';
