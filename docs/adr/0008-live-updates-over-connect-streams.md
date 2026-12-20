# 0008: Live updates reach the web app over two Connect server streams

*   **Status:** Accepted. The fan-out between processes is superseded by [0016](0016-control-plane-roles.md).
*   **Date:** 2026-12-06
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#81](https://github.com/LeonBerner/jidoka/issues/81)

## Context

The web app polled. The board, the inbox and a job asked again every 2 to 10 seconds. A running
job's output asked again every 2 seconds. A change took up to 10 seconds to show, and an idle
tab still cost a request every few seconds.

Since [ADR 0007](0007-job-event-log.md), every change to a job appends an event to a gapless
log for that job. The control plane knows when a job changes and in what order.

## Decision

Two server-streaming procedures in the contract, `api/jidoka/v1/jobs.proto`, carry changes.
The same protobuf as the rest of the API types them. The same Connect handlers and access
checks serve them. Jidoka did not need plain SSE: Connect streams over HTTP/1.1 and
HTTP/2, and Connect-Web reads them in the browser with `fetch`.

- **`WatchJob(job_id, since_seq)`** sends the job's events after `since_seq`, in order and
  each once, then every new one. It also names a run each time the run enters the queue,
  starts, ends or sends output. A client that reconnects with the `seq` of the last message it read
  misses no event and sees none twice. The per-job `seq` makes this exact. ADR 0007 numbers a
  job's events under the job's row lock, so they commit in `seq` order.
- **`WatchJobs`** sends the ID of each job that changes. The jobs share no ordered sequence,
  and a global sequence on PostgreSQL commits out of order, so `WatchJobs` has no cursor.
  Its first message says that the stream now watches. A client reads its jobs again after that
  message and misses no change. The UI uses a change only to refresh queries, so a repeated
  change costs a request and never shows wrong data.

The stores call a hook after a transaction commits, never on rollback. The jobs store calls
it for each appended event, each run queued, claimed or completed, and each deleted job. The
runs store calls it when a run's output grows. The control plane fans the hooks out to the
open streams in memory.

The database stays the source of truth. A stream reads the log again after each wake-up, so
two changes that arrive as one wake-up lose nothing. A stream sends at most one batch every
250 ms, so a burst of output costs a client at most four refreshes a second.

In the web app, one `WatchJobs` stream serves the whole signed-in app. It refreshes the job
list, the board, the inbox, the stats and every cached job that names the changed job. The
job page adds one `WatchJob` stream for its job and the output of its runs.

Both streams close while the tab is hidden. A browser allows six HTTP/1.1 connections to one
host across all its tabs. `jidoka start` serves HTTP/1.1 on localhost, so hidden tabs must
not hold connections.

The job, board, inbox, run output and dashboard queries no longer poll. The fleet,
automations and setup still poll, because a job change does not tell them anything.

## Consequences

- A change reaches an open page in under a second, and an idle page sends no requests.
- The streams are in-memory fan-out, so they rely on one control-plane process. SQLite runs in
  one process, and Cloud Run runs `--max-instances=1`. During a rolling deploy, two revisions
  overlap briefly, and a stream on one revision does not hear commits on the other. The stream
  catches up when it reconnects. A control plane split into several processes (Phase D
  of #67) needs a fan-out between them, such as PostgreSQL `LISTEN`/`NOTIFY`.
- A parent's page shows a child's steps from the child's runs. Those steps move when the
  child's run enters the queue, starts or ends, not with each line of the child's output.
- MCP does not expose the streams yet. An MCP "follow" tool can read `WatchJob` later.
- The web app now calls a Connect client from an effect in one place, the live module that
  opens the streams. Everything else still reads through `useQuery`, as ADR 0006 says.
