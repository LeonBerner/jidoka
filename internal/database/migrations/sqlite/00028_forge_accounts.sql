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

-- A person's GitHub account moves from users to forge_accounts. SQLite cannot drop a
-- UNIQUE column, so users is made again with its rows. The foreign keys of sessions,
-- invites and tokens are checked when the migration commits, once the rows are back.
PRAGMA defer_foreign_keys = ON;
CREATE TABLE users_kept (
  id TEXT NOT NULL,
  role TEXT NOT NULL,
  email TEXT NOT NULL,
  name TEXT NOT NULL,
  avatar_url TEXT NOT NULL,
  invited_by TEXT NOT NULL,
  disabled_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL);
INSERT INTO users_kept SELECT id, role, email, name, avatar_url, invited_by, disabled_at, created_at, updated_at FROM users;
DROP TABLE users;
CREATE TABLE users (
  id TEXT PRIMARY KEY,
  role TEXT NOT NULL CHECK (role IN ('admin', 'member', 'viewer')),
  email TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '',
  avatar_url TEXT NOT NULL DEFAULT '',
  invited_by TEXT NOT NULL DEFAULT '',
  disabled_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL);
INSERT INTO users SELECT id, role, email, name, avatar_url, invited_by, disabled_at, created_at, updated_at FROM users_kept;
DROP TABLE users_kept;
