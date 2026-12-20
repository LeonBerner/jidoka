-- name: ShareSnapshot :one
-- Takes the row's key share lock until the transaction ends. Queues share it
-- with each other, and a prune's lock on a stale row waits for it.
SELECT used_at FROM factory_snapshots WHERE hash = sqlc.arg(hash) FOR KEY SHARE;

-- name: LockStaleSnapshots :many
-- Locks every stale row, in the order of their hashes so that two prunes cannot
-- deadlock, until the transaction ends. A queue that shares a row's lock holds
-- this up until it commits.
SELECT hash FROM factory_snapshots WHERE hash <> sqlc.arg(keep) AND used_at < sqlc.arg(cutoff)
ORDER BY hash FOR UPDATE;
