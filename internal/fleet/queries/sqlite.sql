-- name: LockRunnerContact :one
-- SQLite locks the whole database for a writing transaction, so it has no row locks.
SELECT last_contact FROM runners WHERE name = sqlc.arg(name);
