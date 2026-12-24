# 0034: The jobs row is the truth, and the event log is its history

*   **Status:** Accepted. Supersedes [0009](0009-projections-from-the-event-log.md), and amends
    [0007](0007-job-event-log.md), [0012](0012-retention-by-kind-of-data.md) and
    [0013](0013-durable-execution-with-dbos.md): no event holds a snapshot of its job
*   **Date:** 2026-12-23
*   **Issue:** [#676](https://github.com/LeonBerner/jidoka/issues/676)

## Context

[ADR 0009](0009-projections-from-the-event-log.md) made the `jobs` table a projection of the event
log. Each event held a full copy of the job's row and its human touches. Two commands read the
copies: `jidoka admin rebuild-projections` and `import-events`. No screen, API method, metric or
workflow read them.

The copies had a price:

- A new column of `jobs` also needed a change in a restore query and in a list of every column.
- A migration that changed a column also had to rewrite the stored copies.
- Each event wrote the whole row again. A job that waited at a gate repeated up to 64 KiB of gate
  details. Retention therefore had a rule of its own to empty old copies.

The copies also protected less than they seem to. The store wrote the row and its copy in one
transaction, from the same values. A wrong decision or a lost database file therefore took both.

## Decision

- **The `jobs` row and `human_touches` are the truth.** The store updates them in place, and nothing
  builds them from another table.
- **The event log is the history.** An event says what happened, who caused it and when. It holds no
  copy of the job.
- **Every change to a job still appends an event**, in the same transaction. The claim of a run is
  one of these events, as ADR 0009 decided. `TestEveryChangeToAJobAppendsAnEvent` drives a job
  through every kind of event and fails on a change that skips the log.
- **`rebuild-projections` and `import-events` go away.** `export-events` stays, as an audit log.
- **Retention changes no event.** Its other rules stay as ADR 0012 has them.

## Alternatives

- **Keep the copy of the newest event only.** It is smaller, but each new column still needs the
  restore query and the list.
- **Copy the row as opaque JSON and restore it with SQL.** Then no list needs a person. The two
  databases need different SQL for it, and a migration must still rewrite the copies.

## Consequences

- A new column needs its migration and the queries that use it, and no restore code.
- A person who changes a row by hand, or a defect that writes a wrong row, can no longer undo it from
  the log. The log still says what happened to the job. To get the row back, restore a backup of the
  database.
- A job can no longer move to another database as its log
  ([#84](https://github.com/LeonBerner/jidoka/issues/84)). Move the whole database instead.
- The database is smaller, because an event holds only its facts.
