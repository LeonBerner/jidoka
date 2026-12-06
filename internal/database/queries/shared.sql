-- name: TakeLease :execrows
-- Renews a lease for its holder, or gives it to a new holder when it expired by a time. It
-- changes nothing when another holder has an unexpired lease, or when there is no lease.
UPDATE leader_leases SET holder_id = sqlc.arg(holder_id), lease_expires_at = sqlc.arg(lease_expires_at)
WHERE name = sqlc.arg(name) AND (holder_id = sqlc.arg(holder_id) OR lease_expires_at <= sqlc.arg(now));

-- name: CreateLease :execrows
-- Creates a lease, unless one with that name exists. A single INSERT with ON CONFLICT
-- DO UPDATE could do both this and TakeLease, but sqlc does not rewrite a named
-- argument in the WHERE of an ON CONFLICT clause on SQLite.
INSERT INTO leader_leases(name, holder_id, lease_expires_at) VALUES(sqlc.arg(name), sqlc.arg(holder_id), sqlc.arg(lease_expires_at))
ON CONFLICT(name) DO NOTHING;

-- name: ReleaseLease :exec
DELETE FROM leader_leases WHERE name = sqlc.arg(name) AND holder_id = sqlc.arg(holder_id);
