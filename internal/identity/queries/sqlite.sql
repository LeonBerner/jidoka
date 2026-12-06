-- name: LockActiveTokenNamed :one
-- SQLite locks the whole database for a writing transaction, so it has no row locks.
SELECT id, role, scope FROM tokens WHERE name = sqlc.arg(name) AND revoked_at IS NULL;
