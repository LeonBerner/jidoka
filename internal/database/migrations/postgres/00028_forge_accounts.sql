-- +goose Up
-- A person's account on a forge: github.com's from signing in, another's linked by an
-- admin. One account per forge per person, and one person per account. account_id is
-- the forge's numeric ID, which never changes; login is the name it had when last seen.
CREATE TABLE forge_accounts (
  user_id TEXT NOT NULL REFERENCES users(id),
  host TEXT NOT NULL,
  account_id TEXT NOT NULL CHECK (account_id != ''),
  login TEXT NOT NULL,
  PRIMARY KEY (user_id, host),
  UNIQUE (host, account_id));
INSERT INTO forge_accounts (user_id, host, account_id, login)
SELECT id, 'github.com', github_id, github_login FROM users WHERE github_id IS NOT NULL;

-- A person's GitHub account now lives in forge_accounts.
ALTER TABLE users DROP COLUMN github_id;
ALTER TABLE users DROP COLUMN github_login;
