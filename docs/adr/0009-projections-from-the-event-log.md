# 0009: The jobs read model is a projection of the job event log

*   **Status:** Accepted, amended by [0012](0012-retention-by-kind-of-data.md)
*   **Date:** 2026-12-06
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#80](https://github.com/LeonBerner/jidoka/issues/80)

## Context

[ADR 0007](0007-job-event-log.md) appends an event for every change to a job. The board, the
job page and the dashboard still read tables that the store updates in place. Nothing showed
that those tables match the log, and one write skipped the log: a run's claim moved the
job's `updated_at` with no event.

## Decision

The `jobs` table and `human_touches` are projections of `job_events`. The board, the job page and
the stats read only these two tables from the jobs store. The store computes the stats when a reader
asks for them, so they need no table of their own. `job_entries` is a log of its own and not a
projection, because ADR 0007 keeps its text out of event bodies. Runs belong to the runs store, and
`pending_triggers` is an outbox.

Each `job_events` row has a `job` column. It holds a snapshot of the job's `jobs` row (every
column except `seq`) and its touches. The snapshot shows them as they stand after the
transaction applied every effect of that event. The store reads both back inside the
transaction to take the snapshot. The snapshot equals what the store wrote, and no code maps
one field to another.

A job's projection is the snapshot of its last event. (Amended by
[ADR 0012](0012-retention-by-kind-of-data.md): retention empties every other snapshot once it is
old, so only the last one is sure to be there.)

`jidoka admin rebuild-projections` writes each job's projection back over its row and its
touches. It counts the jobs it changed. It skips a job whose log the store wrote before the
`job` column existed. The command rebuilds each job in its own transaction that holds the
job's row, so the command is safe while the control plane runs.

A run's claim is now a `jobs.Decide` event, `RunStarted`, with a `run.started` body. It is
the one change that used to skip the log.

### Alternatives

- **Replay `Decide` over the log.** A replay of the inputs that `Decide` took would give a
  different job whenever a later version of `Decide` decides differently. A rebuild would then
  rewrite history. A log of facts must not depend on the code that reads it.
- **A fold over the public bodies.** A function that rebuilds the job from `api/events/v1`
  bodies would compute the next job a second time, beside `Decide`, and the two could
  disagree. The bodies would also have to carry every column. That makes the public contract
  depend on the store's storage.

The snapshot is the store's own format. It follows the `jobs` table, not `api/events/v1`, so a
change to the table does not change the public events. A snapshot with a field the store no
longer knows fails to decode, and the rebuild stops on it. A renamed or dropped column
can never vanish from a projection without notice. For that reason, a migration that
adds, renames or drops a column of `jobs` or `human_touches` also rewrites the stored
snapshots.

## Consequences

- Every write to `jobs` or `human_touches` happens in a transaction that appends an event. A
  store test builds every job's projection from its events alone. It compares the projection
  with the live tables, so a write that skips the log fails that test.
- A snapshot repeats the row in each event. Gate details, which can be up to 64 KiB, appear only
  in the events of a job that waits at a gate.
- A new projection, such as a summary table for the board, can come from the same snapshots
  or bodies, and rebuild the same way.
- A job can move between databases as its log alone
  ([#84](https://github.com/LeonBerner/jidoka/issues/84)). `jidoka admin export-events` writes each
  event as the store holds it, one JSON line each. `import-events` writes the log into a database
  that does not have the job. Then it writes the job's row and touches from the log, by the path
  that the rebuild takes. The export carries each snapshot in the store's format, and no migration
  rewrites a file. A file therefore imports only into a database whose `jobs` and `human_touches`
  tables have the columns they had.
