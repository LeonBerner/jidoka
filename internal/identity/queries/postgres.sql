-- name: LockActiveTokenNamed :one
-- Locks the row until the transaction ends, so two revokes of one token cannot both win.
SELECT id, role, scope, forge_read, expires_at FROM tokens WHERE name = sqlc.arg(name) AND revoked_at IS NULL FOR UPDATE;
