# internal/runs

A run's lifecycle, and the store that records each run and what it leaves behind.

## Owns

- `internal/runs`: the run state machine. `Decide(run, event)` returns the next run, with no
  I/O.
- `internal/runs/store`: the tables `runs`, `run_activity_events`, `run_progress`,
  `run_stages`, `run_patches` and `run_checkpoints`. The reads in `ended.go` answer what
  `internal/insights` asks about runs.

## Invariants

- `Decide` decides a run's end. The store records the status its caller passes to `Finish`.
- `testdata/decide.golden` lists every state and event. Rewrite it with
  `go test ./internal/runs -update`, then read the diff.
- A cancelled run stays cancelled whatever its runner reports, so its result never lands on a
  later run of the same job (`Run.CancelRequested`).
- No other module writes these tables, and the store knows no job. The jobs store opens the
  transactions that change a job and its run, and calls the methods here that take a `tx`. It
  locks the job's row before the run's (`JobOf`, then `LockRunning`).
- `Expire` ends no run whose runner renewed the lease since `Expired` listed it, and `TimeOut`
  cancels a run only while it is queued and its timeout has passed. The jobs store calls each in
  a transaction that holds the job's row, as a claim does, so of a timeout and a claim only the
  first commits.
- A run is queued with its `queue_timeout_at` and its `head_sha` once, and neither ever changes.
  Only a merge gate run has a `head_sha`.
- `run_stages` keeps one row per step of the run's pipeline, at the step's position. The job's
  trace builds its spans from them
  ([ADR 0011](../../docs/adr/0011-job-traces-from-the-outbox.md)), so a step's position is also
  the number in its span's ID.
- The change, the route, the reviews and the held-out tests a run reported are the run's, not a
  step's, and NULL when it reported none. `ChangesByJob` gives each job the base of its oldest measured run,
  where its work began, and the change of its newest.
- Retention changes a finished run's data only through the methods in `retention.go`, which the
  jobs store calls with the jobs it protects. `CompactOutput` deletes output events, never a
  lifecycle event, and marks the run, so compacting again changes nothing. A run's sequences can
  have gaps afterwards.
- A batch is stored whatever bytes the agent printed. `run_progress.partial` is bytes, since a
  chunk of output can end inside a character, and the step and action go into TEXT columns only
  without NULs and as valid UTF-8, because PostgreSQL refuses anything else
  (`TestEveryBatchOfOutputIsStoredWhateverItsBytes`).
- `Store.OnOutput` is called after `IngestEvents` commits at least one new event, never for a
  repeat or a rollback. The hook says only that the run has output to read.

## Tests

- `go test ./internal/runs` (unit)
- `go test ./internal/runs/store` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
