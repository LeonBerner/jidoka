# 0012: Retention keeps each kind of data for its own time, and compacts what is large

*   **Status:** Accepted
*   **Date:** 2026-12-07
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#84](https://github.com/LeonBerner/jidoka/issues/84)

## Context

The job event log ([ADR 0007](0007-job-event-log.md)) is append-only, and each event holds a
snapshot of its job ([ADR 0009](0009-projections-from-the-event-log.md)), so it grows without
limit. A snapshot repeats the whole job row, up to 64 KiB of gate details included, in every
event of a job that waits at a gate. Only the newest snapshot of a job is ever read. The facts in
an event's body are a few hundred bytes.

Runs grow faster. A run records up to 32 MiB of process output, in events of up to 128 KiB.
Retention deleted a finished run's activity, patch and progress after `server.retention_days`,
and its checkpoint after `server.checkpoint_retention_days`. Until then a job page showed every
byte, and afterwards nothing.

## Decision

Retention ages out each kind of data on its own clock. `jobstore.Retention` lists the kinds, and
`Store.ApplyRetention` walks them every hour on the control plane leader:

| Data | Kept in full for | Then |
| --- | --- | --- |
| A finished run's process output | `server.output_retention_days`, 7 | compacted |
| The rest of its activity, its patch and progress | `server.retention_days`, 30 | deleted |
| A job event's snapshot, except the job's newest | `server.retention_days`, 30 | emptied |
| A run's checkpoint | `server.checkpoint_retention_days`, 7 | deleted, unless its job resumes from it |

A run's data ages from when the run ended, and a snapshot from when its event was written. A
job that is working, waiting or in review, or that waits at a gate, keeps all of it, and so does
a job with a queued or running run. Jobs, runs, steps and the facts of every event are kept for
the job's life.

### Compaction

A step says how it ended at the end of its output. Compaction keeps that end: each step's output,
stdout and stderr in the order they came, becomes one `process.output` event on stdout of at most
16 KiB, in the place of the step's first. When the step printed more, the event holds a line that
says how much was dropped, such as `[3.2 MiB of earlier output dropped after 7 days]`, and then
the last bytes, cut on a rune's edge. The step's other output events are deleted. Lifecycle
events stay, so the job page and `GetRunOutput` show each step as before, with less in it, and
need no change.

A step whose output is one event that fits is left alone, so compacting a run twice changes
nothing. The runs store marks a run it compacted (`runs.output_compacted`), and a partial index
holds the runs still to compact. The hourly pass finds them without reading any run's events,
and a run is read once. A run that was protected when it aged is compacted once it no longer is.
Each run is compacted in a transaction of its own, so a backlog never holds the database for
longer than one run takes.

### Snapshots

An event's snapshot is the store's cache of its job, not a fact. Retention empties the snapshot
of every event older than `server.retention_days` except the newest of its job, and never
changes a body. A job's projection is still the snapshot of its newest event, so
`jidoka admin rebuild-projections` works as before.

### Why job events are not deleted by type

The issue asked for a retention setting for each event type. Deleting events breaks the log's
promise: `seq` has no gap, and the log is the audit of how a job got where it is. It would save
little, too. A body is a few hundred bytes. The snapshots are what is large, and emptying them
keeps every fact. So the retention settings are for kinds of data, not for event types.

### Alternatives

- **Find the runs to compact by reading their events.** Every pass would scan every old run's
  output to learn that it is compact already. The flag costs one column and one index entry a
  run.
- **Remember the last cutoff compacted.** A run that was protected at that cutoff would never be
  compacted.
- **Keep the end of the run's output instead of each step's.** The job page shows output step by
  step, and each step's end says how that step went. A budget for the run would leave the early
  steps empty.

## Consequences

- A finished job holds what its runs printed in full for a week, the end of each step's output
  until `server.retention_days`, and then its log's facts and one snapshot: about 2 KiB a job in
  the store's long-running test, however much its runs printed (`TestRetentionKeepsTheDatabaseBounded`).
- A run's event sequences have gaps once it is compacted. Readers page by cursor and never
  counted on them.
- [ADR 0007](0007-job-event-log.md) said a row is never updated. Its facts still never change,
  and its snapshot may be emptied.
- Delivered outbox rows ([ADR 0010](0010-transactional-outbox.md)) are still kept until their
  job is deleted.
