-- +goose Up

-- tree is the Git tree that a gate saved. No runner can check an older checkpoint, so none stays.
-- start and allowed_secrets are JSON.
DELETE FROM run_checkpoints;
ALTER TABLE run_checkpoints ADD COLUMN tree TEXT NOT NULL DEFAULT '';
ALTER TABLE run_checkpoints ADD COLUMN start TEXT NOT NULL DEFAULT '';
ALTER TABLE run_checkpoints ADD COLUMN allowed_secrets TEXT NOT NULL DEFAULT '';
