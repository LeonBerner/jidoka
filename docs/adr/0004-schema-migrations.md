# 0004: One goose migration history for SQLite and PostgreSQL

*   **Status:** Accepted
*   **Date:** 2026-12-06
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#74](https://github.com/LeonBerner/jidoka/issues/74)

## Context

The store kept two schemas. SQLite created its tables from a DDL string in
`internal/tickets/store.go`, then added later columns with `addColumns` and ran
cleanup statements on every start. PostgreSQL had its own list of twelve versioned
migrations in `postgres.go`. A developer had to write every schema change twice, in
two styles, and nothing checked that the two engines ended up with the same tables.
They had already drifted: SQLite had `seq` indexes that PostgreSQL lacked, and
`projects.repo` was case-insensitive on one engine only.

## Decision

Use [goose](https://github.com/pressly/goose) as a library, with one migration
history for both engines.

- **Where migrations live.** Migrations live in `internal/database/migrations/sqlite/`
  and `internal/database/migrations/postgres/`, and the binary embeds them. Every
  version has one file in each folder with the same name. The files differ only where
  the SQL must. An identity column is `BIGINT GENERATED ALWAYS AS IDENTITY` on
  PostgreSQL, and `INTEGER PRIMARY KEY AUTOINCREMENT` or a `number_<table>_<column>`
  trigger on SQLite. Binary data is `BYTEA` or `BLOB`.
- **One check keeps them equal.** `TestEnginesShareOneMigrationHistory` fails when a
  version is missing for one engine. `TestEnginesShareOneSchema` migrates a fresh
  database on each engine and compares every column, primary key, index and
  foreign key. The CI PostgreSQL job runs it.
- **When migrations run.** `database.Open` migrates before it returns. On PostgreSQL,
  goose holds a session advisory lock, so one replica migrates at a time.
- **The baseline.** Version 32, `00032_schema.sql`, is the whole schema. On 2026-12-15 it
  replaced versions 1 to 32, and a dump of each engine's schema matched before and
  after. It keeps the number of the last version that it replaced, so a database that
  those versions built opens unchanged. A fresh database gets the same schema in one step.
  The next change is `00033`.
- **Old and new databases.** A database at an older version has no upgrade path: delete
  it and start fresh ([ADR 0002](0002-no-backward-compatibility.md)). `Open` refuses a
  database whose version is past the newest migration that it has. A newer Jidoka made that
  database, and this build does not know its schema. Jidoka never migrates down.
- **Adding a change.** Add `NNNNN_name.sql` to both folders, with `-- +goose Up`.
  Write no `Down` section: Jidoka never migrates down.

## Alternatives

- **Atlas.** Atlas diffs a declared schema against a live database and plans the
  change. Atlas needs its CLI and a scratch database at development time. Its
  declarative mode hides the SQL that a reviewer needs to read. Jidoka's changes are small
  and additive, so plain SQL files are enough.
- **A hand-written runner.** That is what `postgres.go` was. goose already handles
  version tracking, statement splitting and locking, so Jidoka gains nothing from a
  runner of its own.

## Consequences

- Adding a column is two short SQL files and no Go code.
- Each SQLite connection sets its pragmas (`busy_timeout`, `journal_mode=WAL`,
  `foreign_keys`) in its DSN, so they hold inside goose's transactions.
- Typed queries with sqlc build on this history ([ADR 0005](0005-typed-queries-with-sqlc.md)).
