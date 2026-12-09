-- +goose Up
-- An invite for a GitHub account names the account by its numeric ID, which never changes.
-- The login is kept to show who the invite is for.
ALTER TABLE invites ADD COLUMN github_id TEXT NOT NULL DEFAULT '';
DROP INDEX idx_invites_github_login;
CREATE INDEX idx_invites_github_id ON invites(github_id) WHERE accepted_at IS NULL AND revoked_at IS NULL;
