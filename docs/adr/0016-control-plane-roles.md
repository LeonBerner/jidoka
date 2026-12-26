# 0016: The control plane runs as roles of one binary, which share changes over PostgreSQL

*   **Status:** Accepted, amended by [0037](0037-no-mcp-server.md)
*   **Date:** 2026-12-08
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#96](https://github.com/LeonBerner/jidoka/issues/96)

## Context

`jidoka start` runs the whole control plane in one process: the API, the streams that watch
jobs, and the leader's work behind the `control-plane` lease. The API and the streams scale
with the number of people and runners. The leader's work does not scale, because one process
does it at a time. To scale the API and the streams on their own, each part must run in a
process of its own.

Two parts of the control plane assumed one process:

- The streams (`WatchJobs`, `WatchJob` and the runner stream) heard of a commit from the hooks of
  the stores, in memory ([ADR 0008](0008-live-updates-over-connect-streams.md)). A stream on one
  process did not hear a commit on another until its client reconnected.
- The outbox worker heard from the same hooks that a commit wrote to the outbox. On another
  process, it waited for its next one-second tick.

The processes already shared a job's workflow through the database. A process that does not
lead wakes a workflow through a DBOS client ([ADR 0013](0013-durable-execution-with-dbos.md)).

## Decision

`jidoka start --role=api|scheduler|fanout|all` picks the part of the control plane that a
process runs. `all` is the default, so a self-hosted control plane is one process as before.

| Role | Serves | Runs the leader's work |
| --- | --- | --- |
| `all` | Everything | Yes, when it holds the lease |
| `api` | The API, the streams, MCP, the runner protocol, OAuth and the web app | No |
| `scheduler` | `/healthz` | Yes, when it holds the lease |
| `fanout` | `WatchJobs`, `WatchJob` and `/healthz` | No |

Every role listens on `server.listen`, so each process answers a health check. The `api`
role also serves the streams. A deployment of `api` and `scheduler` is complete.
`fanout` is an extra tier, and a proxy sends the stream paths to it.

On PostgreSQL, the processes share changes over one `LISTEN`/`NOTIFY` channel,
`database.Channel`. A process hears its own changes in memory, as before. It also sends its
changes on the channel, many to a notification, and it hears the changes of the other processes
there. A notification names the process that sent it, so a process ignores its own. The channel
name holds the schema. Deployments and tests that share a database in different schemas
therefore do not hear each other.

A change is still only a wake-up. The database is the truth, and a stream reads it again
when it wakes. A notification can get lost while the listening connection reconnects. That
costs the same as a missed wake under ADR 0008. The stream catches up when its client
reconnects, and a runner looks again after its backstop.

On SQLite, `jidoka start` refuses a role other than `all`. SQLite has no `NOTIFY`, and one
host runs the database.

## Consequences

- The `api` and `fanout` roles scale to many replicas. The `scheduler` role can run more than
  one replica, but only the lease holder works, and the others wait to take over.
- This decision closes the fan-out between processes that ADR 0008 left open. During a rolling
  deploy on PostgreSQL, a stream on one revision now hears commits on the other.

- Each change on PostgreSQL costs one `pg_notify` call. A goroutine sends it after the commit,
  and batches the changes made since its last send.
- `jidoka reload` reloads the process it reaches. With split roles, restart the processes
  to change their configuration.
- `internal/e2e/roles_test.go` runs the three roles as separate processes on PostgreSQL. CI
  runs it in the PostgreSQL job.
