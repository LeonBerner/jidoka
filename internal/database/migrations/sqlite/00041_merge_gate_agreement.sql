-- +goose Up

-- merge_gate_at is when the merge gate's verdict was recorded, while it waits for what a person
-- does with the pull request. The other three count the verdicts of the job that were answered:
-- those the person bore out, those that would have merged what the person changed or closed, and
-- those that held what the person merged as it was.
ALTER TABLE jobs ADD COLUMN merge_gate_at TEXT;
ALTER TABLE jobs ADD COLUMN gate_agreed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN gate_too_loose INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN gate_too_strict INTEGER NOT NULL DEFAULT 0;
