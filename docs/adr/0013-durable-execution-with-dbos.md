# 0013: DBOS Transact runs orchestration, on SQLite and on PostgreSQL

*   **Status:** Accepted, amended by [0034](0034-the-jobs-row-is-the-truth.md)
*   **Date:** 2026-12-07
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#88](https://github.com/LeonBerner/jidoka/issues/88)

## Context

Jidoka writes its own waits, retries and timers. A gate's timeout is `gate_timeout_at`, and
`Engine.Tick` sweeps it. `engine.CheckPRs` polls CI and merges, and `sources.Poller` polls issues.
Each loop runs only in the process that holds the 45 s lease in `leader_leases`. The state they
need is in the database, so they survive a restart. Each one is still a loop over rows, and
nothing ties a job's steps together in one place.

Since [#86](https://github.com/LeonBerner/jidoka/issues/86), every module starts, signals and
cancels a job through the `Orchestrator` port (`internal/orchestrator`). A durable
workflow engine can therefore take the engine's place behind it. The engine must keep
`jidoka start` working as one binary with SQLite.

## Options

| | DBOS Transact Go | River | Restate | Temporal |
| --- | --- | --- | --- | --- |
| What it is | Durable workflows as a library | A job queue as a library | Durable execution server | Durable execution server |
| Go SDK | Yes, v1.10.0 | Yes, v0.51.2 | Yes | Yes, the most mature |
| Extra service for self-hosters | None | None | The Restate server | The Temporal server and its database |
| SQLite | Yes, through `modernc.org/sqlite`, the driver Jidoka already uses | Yes, `riversqlite`, slower than PostgreSQL | No. It keeps its own log. | Only in the development server |
| Waits and signals | `Recv` with a timeout, `Send`, `Sleep` | None. Workflows are in River Pro, which is paid. | Yes | Yes |
| Changing workflow code | A fixed `ApplicationVersion`, with `Patch` and `DeprecatePatch` | Not needed, because jobs are not replayed | Each deployment is immutable | `GetVersion` and Worker Versioning |
| Licence | MIT | MPL-2.0 | Server BSL 1.1, SDK MIT | MIT |
| Operations | Its tables in Jidoka's database | Its tables in Jidoka's database | A second process with its own storage | A cluster of services and a database |

Restate and Temporal each need a service that self-hosters would have to run. That breaks the
rule of one binary, so the spike tested only DBOS and River.

## The spike

The spike ran one path on each engine, on SQLite and on PostgreSQL 17. A gate waits with a 6 s
timeout. The script kills the process with `SIGKILL`, and a new process starts. Then either the
timeout or an approval ends the gate. The code, the script and every number are on the branch
[`spike/88-durable-engine`](https://github.com/LeonBerner/jidoka/tree/spike/88-durable-engine/spike/durable),
in [`RESULTS.md`](https://github.com/LeonBerner/jidoka/blob/spike/88-durable-engine/spike/durable/RESULTS.md).
The table below comes from 24 runs, three of each case.

| | DBOS, SQLite | DBOS, PostgreSQL | River, SQLite | River, PostgreSQL |
| --- | --- | --- | --- | --- |
| Gate ended once after `SIGKILL` | 6 of 6 | 6 of 6 | 6 of 6 | 6 of 6 |
| Timeout fired after the deadline | 4 to 6 ms | 37 to 42 ms | 35 ms to 12.9 s | 15.3 to 16.0 s |
| Approval to outcome | 5 ms to 1.0 s | 34 to 53 ms | 2 to 3 ms | 8 to 14 ms |
| Restart to ready | 14 to 22 ms | 41 to 52 ms | 16 to 19 ms | 35 to 41 ms |

- DBOS records the `Recv` deadline as a step, so a recovered workflow waits only for the time
  that is left.
- River's timeout was late because its scheduler runs only on the leader. The killed process
  held the leader lease for 15 s. River's approval is fast because the spike wrote it as a
  plain conditional `UPDATE`. River has no way to signal a waiting job.
- DBOS on SQLite has no `LISTEN`. One approval waited for its 1 s poll.
- A second script resumed a waiting gate from a different binary. With a fixed
  `ApplicationVersion`, the new binary ended the gate on time. With DBOS's default version, a
  hash of the binary, the new binary never recovered the gate.

River would replace the timers and nothing else. The gate's state, the race between an
approval and a timeout, and every signal would stay Jidoka's code, as they are today. DBOS
replaces the loop. A job's waits for a gate, for CI and for a merge become one function that a
person can read from top to bottom.

## Decision

DBOS Transact Go is Jidoka's durable execution engine. It becomes the adapter behind the
`Orchestrator` port. The built-in engine's loops go away as their work moves to DBOS.

- **One engine on both databases.** DBOS runs on SQLite and on PostgreSQL, so SQLite mode does
  not keep the built-in engine. On PostgreSQL, DBOS keeps its tables in the `dbos` schema of
  Jidoka's database. On SQLite, DBOS keeps them in Jidoka's database file through
  `Config.SQLiteSystemDB`. Their names do not clash with Jidoka's tables. A backup of the
  database holds both.
- **The event log is still the truth.** A workflow holds no job state. Each step that changes
  a job applies an event through the jobs store and `jobs.Decide`, as the engine does today
  ([ADR 0007](0007-job-event-log.md), [ADR 0009](0009-projections-from-the-event-log.md)). DBOS
  decides when a step runs. The jobs store decides what the step does to the job.
- **A fixed application version.** Jidoka sets `ApplicationVersion` to a constant in code and
  changes workflow code with `dbos.Patch`. It never uses DBOS's default, because the default
  leaves a gate waiting forever after an upgrade. The constant changes only together with a
  fresh database ([ADR 0002](0002-no-backward-compatibility.md)).
- **One executor, on the leader.** Open-source DBOS recovers only the workflows of its own
  `ExecutorID`. To recover the workflows of another executor, DBOS needs Conductor or Transact
  Enterprise. Jidoka runs workflows only in the process that holds `leader_leases`, with one
  fixed `ExecutorID`. The other replicas start and signal workflows with a DBOS client.
- **The leader handover.** A new leader launches DBOS with the same `ExecutorID`, so it
  recovers the workflows of the leader before it. An old leader that loses the lease stops
  DBOS before the lease runs out. The spike did not test this handover. The first change that
  uses DBOS must test it.
- **No paid features.** Jidoka does not use Conductor or Transact Enterprise. It uses no
  `SuspendMode`, `AutoUpgrade` or `Sharding`. Without `SuspendMode`, each waiting job holds one
  goroutine on the leader.
- **DBOS migrates its own tables.** They are outside the goose history in
  [ADR 0004](0004-schema-migrations.md), and `TestEnginesShareOneSchema` does not compare them.
  The pinned DBOS version decides their schema.

## Consequences

- `gate_timeout_at` and the sweep in `Engine.Tick` go away when the gate moves to `Recv`.
  `engine.CheckPRs` goes away when the wait for CI and merge moves to a workflow.
- The `dbos` module and its dependencies enter `go.mod`. The `modernc.org/sqlite` and `pgx`
  drivers are already in Jidoka's `go.mod`.
- On SQLite, a signal can wait up to 1 s, DBOS's poll interval. It took 5 ms in two of the
  three approvals the spike measured.
- Workflow code must follow DBOS's rules: it must be deterministic, and side effects go in steps.
  [Jobs and runs](../dev/jobs-and-runs.md#the-workflow) states those rules.
- Leader-only execution keeps today's model. To run workflows on every replica (phase D),
  Jidoka needs another way to recover a dead replica's workflows, and a new record.
