# internal/insights

Measures what Jidoka did: the stats Insights and Home show, the ledger, each job's figures and the report
of an eval.

## Owns

- `internal/insights`: the figures. It owns no table.

## Invariants

- It runs no SQL and never imports `internal/database`. It reads facts about jobs from the
  jobs store and facts about runs from the runs store
  ([`internal/archtest`](../archtest/imports_test.go)).
- It joins jobs and runs in Go, by job ID. A figure that needs a new fact gets a query in the
  store that owns the table, not here
  ([ADR 0005](../../docs/adr/0005-typed-queries-with-sqlc.md)).
- `Stats` reads only the days it shows, and the month so far for spend.

## Tests

- `go test ./internal/insights` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
