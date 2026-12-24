# internal/database

The database module opens SQLite or PostgreSQL, migrates the schema, and hands every module a pool
and transactions.

## Owns

- `internal/database`:
  - `Open`, and the goose migrations in `migrations/sqlite` and `migrations/postgres`
  - `InTx` and `InTxReadOnly`
  - `Stamp`, and `RandomHex` for the random part of an ID
  - leader election over the `leader_leases` table, the one table that it owns
  - `Channel`, which carries short messages between processes over PostgreSQL
    `LISTEN`/`NOTIFY`.
- `internal/database/databasetest`: fresh migrated databases for tests. On SQLite each one is a
  copy of a `Template` that the test process migrates once. The copy saves time, because a
  migration under the race detector takes most of a second. `Open` still checks the copy's
  migrations.
- With `JIDOKA_TEST_ONLY_POSTGRES` set, `OpenSQLite` skips its test. The PostgreSQL job of CI sets it,
  because the Linux tests run those tests. A test that compares both engines opens its SQLite
  database through `SQLitePath`.

## Invariants

### Boundaries

- **It knows no module.** The module imports only itself and the shared kernel. Each module owns
  its tables and runs its own generated queries on the pool or a transaction. Held by
  [`internal/archtest`](../archtest/imports_test.go).
- **Times.** Every module stores a time with `Stamp`, so stored times compare correctly as text.

### Migrations

- **One history.** `00032_schema.sql` is the baseline, and the migrations after it complete the
  schema. A schema change is a new `NNNNN_name.sql` in both migration folders, with the same name
  and only a `-- +goose Up` section ([ADR 0004](../../docs/adr/0004-schema-migrations.md)). Held
  by `TestEnginesShareOneMigrationHistory` and `TestEnginesShareOneSchema`.
- **Migrate on open.** `Open` migrates before it returns. On PostgreSQL, one replica migrates at a
  time, under an advisory lock.
- **No newer databases.** `Open` refuses a database at a version past its newest migration,
  because a newer Jidoka made that database. Held by
  `TestOpenRefusesADatabaseAheadOfItsMigrations`.

### Security

- **File modes.** A SQLite database and its `-wal` and `-shm` files are readable only by their
  owner (mode 0600), whether `Open` makes them or finds them. Held by
  `TestSQLiteFilesAreReadableOnlyByTheirOwner`.
- **Verified TLS.** `Open` refuses a PostgreSQL host on the network unless TLS checks the server's
  certificate (`sslmode=verify-full` or `verify-ca`). It checks every host that pgx can try. A
  Unix socket or a loopback address can go without. Held by
  `TestPostgresRefusesARemoteHostWithoutVerifiedTLS`.

### Processes

- **Channels.** A `Channel`'s name holds the schema, so processes in different schemas of one
  database do not hear each other. `DB.Channel` is nil on SQLite. `Listen` returns once it
  listens.
- **One leader.** Two replicas never both hold a lease. Held by
  `TestLeaderLeaseConcurrentContentionSingleWinner`.

## Tests

- `go test ./internal/database` (contract, on SQLite). Set `TEST_POSTGRES_URL` for PostgreSQL,
  which `TestEnginesShareOneSchema` needs.
