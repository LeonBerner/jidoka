-- name: LockRunnerContact :one
-- Locks the row until the transaction ends, so a removal and a runner asking
-- for work cannot both win.
SELECT last_contact FROM runners WHERE name = sqlc.arg(name) FOR UPDATE;
