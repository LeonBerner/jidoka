# 0007: Every change to a job appends a versioned event to a per-job log

*   **Status:** Accepted, amended by [0012](0012-retention-by-kind-of-data.md) and
    [0034](0034-the-jobs-row-is-the-truth.md)
*   **Date:** 2026-12-06
*   **Issue:** [#79](https://github.com/LeonBerner/jidoka/issues/79)

## Context

A job's columns hold only its latest state. A second gate overwrites the first, and a new merge
gate judgment overwrites the old one. When a job runs again, it lets go of its finished pull
request. Nothing records how a job got where it is, so the dashboard, an audit and a replay
all have to guess.

## Decision

`job_events` holds one row for every change to a job. `(job_id, seq)` is the primary key,
and `type`, `version`, `body` (JSON text), `actor` and `at` describe the event. The
contract is `api/events/v1`: one plain Go struct per event type, like `api/runner/v1`.

`jobs.Decide` drives it. Every event that a job accepts returns one `jobs.Append` effect, first.
An event that the job cannot take returns none. The store's `record` writes the row in the
same transaction that saves the job, so the log and the job never disagree.
`CreateJob` appends `job.created` for the row it just inserted.

The sequence has no gap. One statement numbers the row as `MAX(seq) + 1` of its job. The store
only appends in a transaction that holds the job. SQLite has one writer, and on PostgreSQL the
transaction took the job's row `FOR UPDATE` before it decided. The primary
key turns a missed lock into an error and never a gap or a duplicate. A sequence object
would leave holes on rollback.

A body records what a later change overwrites in the job columns. It leaves out text that already
lives in `job_entries`: reports, comments and input bodies.

### Why `run_activity_events` stays a separate stream

The log records decisions about a job. Run activity is evidence of a run. The runner assigns
its sequence, and the control plane replays it idempotently. It is raw step output in high
volume, up to 128 KiB an event. It belongs to one run, and it has its own retention.
In the job log, it would drown the decisions and tie two retention policies together.

### Versioning

- Nothing updates or deletes a row, except when Jidoka deletes its whole job. (Amended by
  [ADR 0012](0012-retention-by-kind-of-data.md): its facts never change, and retention can empty
  its snapshot, which ADR 0009 added as the store's cache.)
- A new optional field keeps the version. If you remove or rename a field, or change its
  meaning, bump the version. A reader must decode every version that it can meet. While
  [ADR 0002](0002-no-backward-compatibility.md) holds, a database may start fresh instead.
- Never reuse a type name for a different event.

## Consequences

- Every state change has a row to read, so gate, merge gate and pull request history survive.
  `Store.Events` reads a job's log in order. No API, MCP tool or screen shows it yet.
- A new event is a new body in `api/events/v1` and a branch in `jobs.logged`. The decide test
  fails when an accepted event appends nothing.
- `DeleteJob` deletes a job's rows and its events together.
