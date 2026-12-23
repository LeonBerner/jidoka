-- name: LockActiveTokenNamed :one
-- SQLite locks the whole database for a writing transaction, so it has no row locks.
SELECT id, role, scope, forge_read, expires_at FROM tokens WHERE name = sqlc.arg(name) AND revoked_at IS NULL;
