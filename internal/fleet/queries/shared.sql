-- name: AddRunner :exec
-- Records a runner's first hello, whose labels and isolation are the most it may ever claim.
-- A runner already recorded keeps its row.
INSERT INTO runners(name, kind, harnesses, labels, isolation, slots, last_contact, probed, allowed_labels, allowed_isolation)
VALUES(sqlc.arg(name), sqlc.arg(kind), sqlc.arg(harnesses), sqlc.arg(labels), sqlc.arg(isolation), CAST(sqlc.arg(slots) AS BIGINT), sqlc.arg(last_contact), CAST(sqlc.arg(probed) AS BIGINT), sqlc.arg(labels), sqlc.arg(isolation))
ON CONFLICT(name) DO NOTHING;

-- name: GetRunnerAllowance :one
SELECT allowed_labels, allowed_isolation FROM runners WHERE name = sqlc.arg(name);

-- name: UpdateRunner :exec
-- Stores what a runner said about itself, and replaces what it said before.
UPDATE runners SET
    kind = sqlc.arg(kind),
    harnesses = sqlc.arg(harnesses),
    labels = sqlc.arg(labels),
    isolation = sqlc.arg(isolation),
    slots = CAST(sqlc.arg(slots) AS BIGINT),
    last_contact = sqlc.arg(last_contact),
    probed = CAST(sqlc.arg(probed) AS BIGINT)
WHERE name = sqlc.arg(name);

-- name: TouchRunner :exec
UPDATE runners SET last_contact = sqlc.arg(last_contact) WHERE name = sqlc.arg(name);

-- name: DeleteRunner :exec
DELETE FROM runners WHERE name = sqlc.arg(name);

-- name: ListRunners :many
SELECT name, kind, harnesses, labels, isolation, CAST(slots AS BIGINT) AS slots, last_contact, CAST(probed AS BIGINT) AS probed
FROM runners ORDER BY name;
