-- name: ShareSnapshot :one
-- SQLite locks the whole database for a writing transaction, so it has no row locks.
SELECT used_at FROM factory_snapshots WHERE hash = sqlc.arg(hash);

-- name: LockStaleSnapshots :many
-- SQLite locks the whole database for a writing transaction, so it has no row locks.
SELECT hash FROM factory_snapshots WHERE hash <> sqlc.arg(keep) AND used_at < sqlc.arg(cutoff)
ORDER BY hash;
