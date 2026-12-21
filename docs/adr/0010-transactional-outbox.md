# 0010: What Jidoka sends outside itself goes through a transactional outbox

*   **Status:** Accepted
*   **Date:** 2026-12-07
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#82](https://github.com/LeonBerner/jidoka/issues/82)

## Context

Jidoka sent messages to other systems four ways, each with its own code:

- Child-job triggers were rows in `pending_triggers`.
- Comments on issues were `job_entries` rows, posted and then marked as posted.
- A goroutine sent the `notify.webhook` post, so a crash lost it and nothing retried a
  failure.
- Tracker reports compared each job's state with `tracker_reports` on every poll.

A crash between the send and the record sent a message twice. A crash before the send could
lose one.

## Decision

The jobs store writes each outbound message as an `outbox` row, in the same transaction that
appends the event that causes it ([ADR 0007](0007-job-event-log.md)). A rolled-back event leaves
no row, and a committed event always has its rows. `jobs.Decide` returns the effects that become
rows: `Post` for a message, `StartLinked` for triggers and `Notify` for the webhook. Each row has a
key that is unique and deterministic. The store builds the key from the job, the event's `seq`,
the kind and the effect's position. For a trigger, the key is the child's source key.

One worker in `internal/engine` delivers due rows. The leader runs it every second, and the
store's `OnChange` hook wakes it after each commit. To claim rows, it moves `next_attempt_at`
forward in one conditional update, so two processes never send one row at once.

A success sets `delivered_at`. A failure counts the attempt and keeps `last_error`. The worker
then retries after a backoff that doubles from 1 second up to 1 hour. A failure that the target
calls permanent ends the row and keeps the error.

The key is the idempotency key wherever the target takes one:

| Kind | Target | After a crash between the send and the record |
| --- | --- | --- |
| `trigger` | the intake, keyed by the child's source key | no duplicate |
| `webhook` | the `notify.webhook` URL, with `Idempotency-Key` | at most one duplicate, unless the receiver honors the key |
| `message` | a comment on a GitHub or Forgejo issue | at most one duplicate, because comments take no key |

Tracker reports move onto the outbox in a second change. The same change makes the job page
show failed deliveries.

## Consequences

- `pending_triggers`, `job_entries.posted_at` and the webhook goroutines are gone.
  ADR 0009 calls `pending_triggers` an outbox, and that table is now this one.
- A person can see and retry every delivery: the row stores `attempts`, `last_error` and
  `next_attempt_at`.
- When a shutdown cuts off a send, the worker sends it again once its claim runs out, after at
  most two minutes.
- Delivered rows stay until Jidoka deletes their job. Retention for the event log (#84) can cover
  them too.
