# Jobs and runs

Read this page before you change `internal/jobs`, `internal/runs`, `internal/engine`,
`internal/orchestrator`, `internal/sources` or `internal/fleet`. It gives the rules that hold across
these modules, and that no single function shows. [Architecture](../../ARCHITECTURE.md) gives the
parts and a job's life.

## One place decides

`jobs.Decide` changes a job, and `runs.Decide` changes a run. Both are pure functions. The stores
write what they return, and the engine only turns what runners and forges report into events.

- The engine never sets a job's state and never counts a retry. It gives `Decide` the pipeline's retry
  policies with the event.
- An event that a job cannot take is an `*IllegalError`, never a silent no-op.
- `testdata/decide.golden` lists each state against each event. Rewrite it with
  `go test ./internal/jobs -update` or `go test ./internal/runs -update`. Then read the diff, because
  each changed line is a change in behavior.
- An eval job makes the moves that any job makes, but nothing that it does reaches outside Tsune.
- `Job.ActsFor` moves to whoever last ran the job. `Store.StartedBy` gives who started it. Do not take
  one for the other.

Every module starts, signals and cancels a job through the `Orchestrator` port. Each new way to start a
job goes through `sources.Intake`, with a source key. A repeated key gives the job that it made first.

`Start` and `Signal` ask `Access` who may write. These calls ask nothing, so their caller checks first:

- `Cancel`: that the person may read the repository
  ([ADR 0027](../adr/0027-the-forge-decides-who-may-read-a-repositorys-jobs.md)).
- The signals `Merged` and `MergeSent`: that the person may write.
- `Engine.Complete`, `Engine.Heartbeat` and `Store.IngestEvents`: that the run belongs to the runner.

`engine.New` refuses an engine with no `Access`. With no `Writer`, nobody reads a comment that says
stop, so Tsune merges no pull request by itself.

## One transaction for each event

The jobs store does all of this for one event, in one transaction:

1. It locks the job's row.
2. It calls `Decide`.
3. It saves the job, and the run that the event is about.
4. It appends one event to `job_events`.
5. It writes a row to the `outbox` for each thing that Tsune must tell the world outside.

The `jobs` row and `human_touches` are the truth. The event log is their history, and nothing builds a
job from it ([ADR 0034](../adr/0034-the-jobs-row-is-the-truth.md)). Each write to one of them needs an
event in the same transaction. No code updates or deletes an event, except when it deletes the whole
job. [`api/events/v1`](../../api/events/v1/events.go) has the versioning rules of the events.

Only the module that owns a table reads or writes it. A job and its runs change together, so one store,
`internal/jobs/store`, owns the tables of both and opens each transaction that changes them.
`internal/insights` joins jobs and runs in Go, by job ID.

`internal/jobs/record` has the types of a job and its runs, and knows no store. The store turns a row
into one of these types in one place, such as `toJob` for a job.

`engine.Store` is the port of the engine: the interface has each step that the engine needs from the
jobs store. `internal/jobs/store` fills it, and the engine does not import that package. When the
engine needs a new step, name it in the words of the domain and give it one transaction. Add no
general `Save` or `Find`.

[`internal/engine/example`](../../internal/engine/example/example_test.go) is a small program that runs
a job on the core, with no control plane. Start there to build another program.

## Lock order

Take locks in this order, or two transactions can wait for each other:

1. The job's row.
2. The places of its project (`LockPlaces`), only in a claim.
3. The run's row.

A function that needs a lock is private to the store and takes its `transaction`, so no other package
can call it. `lockJobAndRun` takes the first and the third lock for a change to a running run.

These rules keep the order cheap:

- A claim skips a job that another transaction holds (`SKIP LOCKED`), so the only lock that it waits
  for is the places of a project. It takes the places of one project at most.
- A claim, a queue timeout and an expired lease all hold the job's row first. Of two that race, only
  the first commits.
- To queue a run, a transaction takes a shared lock on the row of its factory snapshot. A prune locks
  the stale rows first and only then asks which snapshots are in use. It never deletes a snapshot that
  a run needs.
- Retention locks the jobs of a batch, in the order of their IDs, before it deletes anything of their
  runs. A delete of a job deletes the same rows in another order.
- A change of a home repository and the removal of a project both lock every row of `projects`.

## Leases

There are three kinds of lease:

| Lease | Who holds it | When it runs out |
| --- | --- | --- |
| Run lease, 10 minutes | A runner, for each run. Heartbeats renew it. | `ExpireLeases` ends the run, and `Decide` retries the job. |
| `control-plane` lease, 45 seconds | The leader, one process of the control plane | Another process leads, and recovers the workflows. |
| Outbox claim | The outbox worker, for each row | The next claim takes the row. |

- Only the leader runs the workflows and the background loops. It stops them before its lease runs
  out. Any `api` replica gives the same answer to a request, so a handler keeps no state that changes an
  answer ([ADR 0018](../adr/0018-a-stateless-api-tier.md)).
- A run can outlive its job's workflow. So the leader looks for expired run leases outside any
  workflow.
- A runner that starts again reports the runs that it lost. It stops the processes of all of them
  first, because a reported job can run again at once.
- An unreachable control plane does not stop a run. A Cancel does.

The [`run-leases`](../../.tsune/verify/run-leases/SKILL.md) check models these rules.

## The workflow

Each job is one DBOS workflow ([ADR 0013](../adr/0013-durable-execution-with-dbos.md)). Its one step,
`Engine.Advance`, reads the job, does once what the job waits for, and says how long to wait. Only
`Advance` times out a queued run or a gate, looks at a pull request, or fails a job that cannot run.

- `Durable.Start` and `Durable.Signal` queue the next run themselves, so a job does not wait for its
  workflow after a person acts. The run keeps the factory of the server that answered. If they cannot
  queue it, they log the cause and leave the job to its workflow.
- Two looks can queue a run for one job at the same moment. `QueueRun` asks `Job.MayQueueRun` under
  the lock of the job's row, so the later look queues nothing.
- The run after a report of a runner, such as the merge gate run, waits for the workflow.
- The workflow holds no job state. The store does.
- DBOS replays the workflow's code after a crash, so that code must be deterministic. Put each store
  call and each forge call inside the step. Put a change to the code between the steps behind
  `dbos.Patch`.
- `durableVersion` is a constant, so a new binary recovers the workflows of the old one. Change it only
  together with a fresh database.
- The job's ID is the workflow's deduplication ID, so a job has one workflow at a time.
- A store write and the wake of the workflow are two transactions, and a crash can come between them.
  The supervisor closes the gap. It starts a workflow for each live job that has none.
- A workflow ends after `maxSteps` steps, so that a replay stays short. The supervisor starts the next
  one.

## What a run keeps

A run keeps the factory, the settings and the project overlay that it was queued with. A reload changes
only the runs that Tsune queues after it. These stay live, because an old value could do harm:

- the forges and their tokens
- the answer to who can write
- the project's auto-merge, its cap and its daily budget
- PR Steward's retries.

The engine finds the step that a gate goes on to, or back to, and checks the step of a rerun. A caller
of `Signal` names no step for a gate, so it cannot jump over one. The store refuses when the job moved
on to another run meanwhile.

An approval or a denial can name the run whose gate the person read. `jobs.Decide` refuses it when the
job waits at the gate of another run (`Gate.Run`). An interface that shows a gate names the run that it
shows, and not the run of a new read. It shows no change of another run than the one that its gate names.

A gate's approval covers the head that the person saw. `Assign` refuses the next run when the branch
moved after it.

## The outbox

Each message to the world outside is a row in `outbox`
([ADR 0010](../adr/0010-transactional-outbox.md)). The store writes the row with the event that causes
it, and the engine's one worker sends it. The one exception is the comment that says that work across
repositories is done. The delivery of a `work` row owes it, under a key of its own.

- **At least once.** A crash between a send and its mark sends the row again. So each sender must be
  idempotent. A linked job goes by its source key, a webhook by `Idempotency-Key`, and a tracker by the
  row's key. A comment on a forge has no such key, so it can appear twice.
- **The key.** A row's key comes from the `seq` of its event. The store therefore writes the rows after
  the event.
- **No live settings in a row.** The worker reads the settings when it sends. A row whose target is not
  configured waits, except a `webhook` row, which ends as a no-op.
- **No secrets in a row.** A notification has the job's metadata and the static message of the gate. It
  never has a prompt, the gate's details or the output of an agent.
- **Order.** The `tracker` rows of a job go in order, so a merge never overtakes a start that failed.
  Each kind of row has its own pass, so one slow target delays no other kind.

The [`outbox-delivery`](../../.tsune/verify/outbox-delivery/SKILL.md) check models the claims.

## Change notices

The stores call `OnChange`, `OnOutput` and `Observe` only after the commit. A notice says that something
changed, and never what. A stream reads the database after a notice, from the last `seq` that it sent.
It subscribes before it reads, so it has no gap. A notice can get lost in a crash, so nothing can depend
on one for correctness. A hook returns at once, because it runs on the goroutine that committed.

## Trackers

A tracker adapter fills the port in `internal/tracker`. The comments there give its contract. Three
rules cross the modules:

- The poller only reads. It never tells the tracker what happened to a job, because the outbox does.
- The poller moves its cursor past a time only after it handled every issue of that time. An adapter
  that stops early gives the oldest issues, and never splits a group with one update time.
- An issue starts one job, ever.

## Retention

[ADR 0012](../adr/0012-retention-by-kind-of-data.md) gives each kind of data its own clock. Retention
touches nothing of a job that is not at its end, or that has a run in the queue or in progress. Each
step converges, so the next pass finishes a pass that stopped halfway.
