# internal/runs

The runs module holds a run's lifecycle, and the store that records each run and what it leaves
behind.

## Owns

- `internal/runs`: the run state machine. `Decide(run, event)` returns the next run, with no
  I/O.
- `internal/runs/store`: the tables `runs`, `run_activity_events`, `run_progress`,
  `run_stages`, `run_patches` and `run_checkpoints`. The reads in `ended.go` answer what
  `internal/insights` asks about runs.

## Invariants

### The state machine

- **`Decide` decides.** `Decide` decides a run's end, so the rules are in one pure function. The
  store records the status that its caller passes to `Finish`.
- **The golden file.** `testdata/decide.golden` lists every state and event. Rewrite it with
  `go test ./internal/runs -update`, then read the diff.
- **A cancel is final.** A cancelled run stays cancelled whatever its runner reports
  (`Run.CancelRequested`), so its result never lands on a later run of the same job.

### The store

- **The store knows no job.** No other module writes these tables, and the store knows no job.
  The jobs store opens the transactions that change a job and its run. It calls the methods here
  that take a `tx`.
- **Lock order.** The jobs store locks the job's row before the run's (`JobOf`, then
  `LockRunning`), so two transactions never deadlock.
- **Lease expiry.** `Expire` ends no run whose runner renewed the lease since `Expired` listed
  it.
- **Queue timeout.** `TimeOut` cancels a run only while it is queued and its timeout has passed.
- **A timeout or a claim.** The jobs store calls `Expire` and `TimeOut` in a transaction that holds
  the job's row, as a claim does. This means that of a timeout and a claim, only the first commits.
- **Fixed at queue time.** A run gets its `queue_timeout_at` and its `head_sha` once, when it is
  queued, and neither ever changes. Only a merge gate run has a `head_sha`.
- **Stages.** `run_stages` keeps one row for each step of the run's pipeline, at the step's
  position. The job's trace builds its spans from them ([ADR
  0011](../../docs/adr/0011-job-traces-from-the-outbox.md)). This means that a step's position is
  also the number in its span's ID.
- **Run-level reports.** The change, the route, the reviews and the held-out tests that a run
  reported belong to the run, not to a step. Each is NULL when the run reported none.
- **Changes by job.** `ChangesByJob` gives each job the base of its oldest measured run, where its
  work began. It gives the change of its newest run.

### Retention and output

- **Retention.** Retention changes a finished run's data only through the methods in
  `retention.go`. The jobs store calls them with the jobs that it protects.
- **Compaction.** `CompactOutput` deletes output events, never a lifecycle event, and marks the run,
  so compacting again changes nothing. A run's sequences can have gaps afterwards.
- **Any bytes.** The store keeps a batch whatever bytes the agent printed.
  `run_progress.partial` is bytes, because a chunk of output can end inside a character. The step
  and the action go into TEXT columns only without NULs and as valid UTF-8, because PostgreSQL
  refuses anything else. Held by `TestEveryBatchOfOutputIsStoredWhateverItsBytes`.
- **The output hook.** The store calls the hook that `Store.OnOutput` sets after `IngestEvents`
  commits at least one new event. It never calls the hook for a repeat or a rollback. The hook
  says only that the run has output to read.

## Tests

- `go test ./internal/runs` (unit)
- `go test ./internal/runs/store` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set)
