-- name: UpsertRunner :exec
-- Stores what a runner said about itself, and replaces what it said before.
INSERT INTO runners(name, kind, harnesses, labels, isolation, slots, last_contact, probed)
VALUES(sqlc.arg(name), sqlc.arg(kind), sqlc.arg(harnesses), sqlc.arg(labels), sqlc.arg(isolation), CAST(sqlc.arg(slots) AS BIGINT), sqlc.arg(last_contact), CAST(sqlc.arg(probed) AS BIGINT))
ON CONFLICT(name) DO UPDATE SET
    kind = excluded.kind,
    harnesses = excluded.harnesses,
    labels = excluded.labels,
    isolation = excluded.isolation,
    slots = excluded.slots,
    last_contact = excluded.last_contact,
    probed = excluded.probed;

-- name: TouchRunner :exec
UPDATE runners SET last_contact = sqlc.arg(last_contact) WHERE name = sqlc.arg(name);

-- name: DeleteRunner :exec
DELETE FROM runners WHERE name = sqlc.arg(name);

-- name: ListRunners :many
SELECT name, kind, harnesses, labels, isolation, CAST(slots AS BIGINT) AS slots, last_contact, CAST(probed AS BIGINT) AS probed
FROM runners ORDER BY name;
