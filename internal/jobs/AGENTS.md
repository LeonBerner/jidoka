# internal/jobs

A job's lifecycle, and the store that records it.

## Owns

- `internal/jobs`: the job state machine. `Decide(job, event, now)` returns the next job and its
  effects, with no I/O.
- `internal/jobs/store`: the tables `jobs`, `job_entries`, `job_events`, `outbox`,
  `human_touches`, `source_cursors` and `tracker_label_names`, and the transactions that
  change a job and its runs together.
- `internal/jobs/jobstest`: the run ends tests of the jobs store and of insights feed a job
  (`EndedAs`, `RunEnd`).

## Invariants

- `Decide` is the only place a job's state changes. The store records what `Decide` returned,
  and what `OutOfTurn` returns for the end of a run its job does not take. It never decides.
- `Decide` decides every retry, as the `RetryPolicies` a `RunEnded` carries and the
  `RetryPolicy` a `StewardRequeue` carries say (`retry.go`). A lost runner (`runs.Interrupted`)
  and a run that failed or timed out keep the job working, count the retry in `Job.Retried` and
  set `Job.RetryAt`; past the policy's retries the job fails. A refused run, a run that reported
  a failure, a run that no runner took within its queue timeout (`QueueTimedOut`) and an
  automated job at a gate never retry. A retry runs the run that ended again:
  it resumes where that run did, from the checkpoint it did, which stays. A person's turn
  (`Reply`, `GateApproved`, `RunAgain`) and a PR Steward requeue count lost runners and
  failed runs from zero and clear `RetryAt`; only running the job again, or replying to a job
  with no run going, counts PR Steward's from zero (`retry_test.go`).
- A reply never stops a run (`reply_test.go`). A job with no run going runs again at once. One
  whose run is queued, running or paused at a gate logs the reply and sets `Job.Replied`, which
  only `Decide` sets and clears: a `RunStarted` of any run but the merge gate run clears it,
  because that run reads the whole log, and so does the job's turn ending (a cancel, a denied or
  timed-out gate, `CannotRun`, `QueueTimedOut`). A run that ends while it is set, and would end
  the job, send it to review or leave it to the merge gate run, runs the job again from its first
  step instead (`replyRuns`), as a reply just after the run would, so the replies sent during one
  run lead to one more run, which reads them.
- A run that ends with an open pull request and a `RunEnded.MergeGateHead` leaves the job
  `working`, with `Job.MergeGateHead` set, so its next run is the merge gate run at that head
  ([ADR 0019](../../docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)). A reply that
  waits wins: the job runs from its first step instead. A job's next run starts afresh, resumes
  from a checkpoint, or is the merge gate run, never two of them: `resume` clears the head and
  `judge` clears the resume (`merge_gate_test.go`). The merge gate run reads no reply, so one that
  arrives before it ends sends the job back to its first step.
- A job holds one of its project's places (`Job.HoldsPlace`) from the `RunStarted` of a claim
  until it moves to a state other than working or waiting, whatever the event (`holdsPlace`),
  so its retries, its resume after a gate and its merge gate run belong to the place it took
  (`place_test.go`). `ClaimRun` gives a run of a job that holds no place only while its project
  has a free place under the `ProjectCaps` it is given, by the test `WaitsForPlace` makes for the
  job page (`waitsForPlace`). It counts the places after it locks the
  job and before the run, under `LockPlaces` (an advisory lock on PostgreSQL), so claims at once
  never take more places than the cap (`TestClaimsAtOnceNeverTakeMoreThanAProjectsCap`). A
  project with no free place has the runs of its jobs that hold none left out of the claim, and
  the runs of those that hold one kept (`places_test.go`).
- Every accepted `Decide` returns exactly one `Append`, first, and the store writes it, after
  the other effects, in the transaction that saves the job. `job_events` is append-only and each job's `seq` has no gap:
  the store appends only in a transaction that holds the job's row (`CreateJob` appends for a
  row it just inserted, and `ImportEvents` writes a whole log, `seq` 1 to n, for a job that has
  no row and no events). A row is deleted only with its job, and its facts never change. The
  bodies and their versioning rules are in `api/events/v1` ([ADR 0007](../../docs/adr/0007-job-event-log.md)).
- Every write to `jobs` or `human_touches` happens in a transaction that appends an event, and
  the event's snapshot (`job_events.job`) holds the result: the job's row and its touches, read
  back after every write for the event. `record` appends last, so the store's order is the one
  place that guarantees it. A job's projection is the snapshot of its last event, so the board,
  the job page and the stats read tables that `jidoka admin rebuild-projections`
  (`Store.RebuildProjections`) can rebuild from the log alone. A migration that adds, renames or
  drops a column of either table must also rewrite the snapshots. `job_entries`,
  `outbox`, `source_cursors`, `tracker_label_names` and the runs are not projections.
- A job's log leaves and enters the database as it is stored (`export.go`, `jidoka admin
  export-events` and `import-events`). `Store.ImportEvents` checks every log before it writes
  one, then writes each job in a transaction of its own and builds the job's row and touches
  from the log it wrote, by the path a rebuild takes (`writeProjection`). An import writes no
  `outbox` row, and a job that already has the same log is unchanged, so a second import
  changes nothing (`export_test.go`).
- `Store.OnChange` is called once for each change a transaction made, only after it commits and
  never on rollback: every `appendEvent` (job), `QueueRun`, `ClaimRun`, `CompleteRun`,
  `TimeOutQueue` and `ExpireLease` (job and run), `DeleteJob` and each job `ImportEvents` writes (job), and `MarkDelivered`,
  `RetryDelivery` and `DropDelivery` (the row's job, after their write). A change that writes the
  job's log or a run's lifecycle marks the transaction in the same place, so a new write path cannot forget the stream
  ([ADR 0008](../../docs/adr/0008-live-updates-over-connect-streams.md)). The hook only says "this committed". The
  store owns no fan-out, and a hook returns at once.
- Every message Jidoka sends outside itself is an `outbox` row, written in the transaction that
  appends the event that causes it, or that records the end of a run its job does not take, so
  a crash never loses one (`outbox.go`). `record` writes them after `appendEvent`, because a key
  is built from the event's `seq`: a trigger's is the child's source key, a run's `trace` row's
  is `job:trace:run`, and any other is `job:seq:kind:effect`. A rolled-back event leaves no row,
  and a second write of the same effect adds none. A job's `Post` effect writes a `message`
  row only when the job has an issue, `StartLinked` a `trigger` row for each trigger, and
  `Notify` a `webhook` row whose payload holds the job's metadata and the gate's static
  message, never its prompt, details or output. `Tell` writes a `tracker` row for a job that came
  from a tracker (its origin and source are the tracker's name and its request key is
  `<source>:<issue>`): `Decide` returns one for each milestone a move reaches, and `CreateJob`
  writes the start of a new job, because creation is not an event `Decide` takes. A milestone
  is told when the job reaches it, so a rerun tells its start again. The payload holds the
  issue, the milestone, the pull request's number and the text that comes with it, and what
  depends on live config is read when the row is sent. `Trace` writes a `trace` row ([ADR 0011](../../docs/adr/0011-job-traces-from-the-outbox.md)):
  `Decide` returns it only for a job with a `TraceID`, which the store sets, as 16 random bytes in
  hex, when `CreateJob` runs while `SetTracing(true)`. One `Trace` carries a run that ended, for
  its subtree, and one with no run is the job's own span, for a move into done, failed or
  cancelled, whose payload holds the state and time because the job may change before the row is
  sent. A job that ended and runs again sends its job span again under the same trace. A run a
  person cancelled while it ran never moves its job, which may run again before the run ends, so
  `CompleteRun` and `ExpireLease` record what `OutOfTurn` returns for it: the run's `Trace` and no
  event. A run ends once, so its row is keyed by the run
  (`TestARunCancelledWhileItRunsOwesItsSubtreeOnce`). The store only claims, marks and retries
  rows, and sends a job's `tracker` rows in order; the engine delivers them
  ([engine](../engine/AGENTS.md)). A retry or a drop writes only while the row's
  `next_attempt_at` is still the claim it came from, so a worker whose claim ran out cannot cut
  short the claim of the next (`TestALateRetryOrDropLeavesTheNextClaimStanding`).
- An eval job (`Job.Eval`, source `eval`) makes every move any job makes, but `Decide` drops its
  effects that reach outside Jidoka (`StartLinked`, `Notify` and `Tell`) and never sets its
  `Shipping`, so nothing waits to merge it (`TestAnEvalJobMovesAlikeAndReachesNothingOutside`).
  `CreateJob` lets an eval job, and only an eval job, keep a factory snapshot, which it stores
  in the job's transaction, and a base commit, and gives it no issue to post on (`eval_test.go`).
- `ApplyRetention` ages out each kind of data that `Retention` lists, on its own clock
  ([ADR 0012](../../docs/adr/0012-retention-by-kind-of-data.md)). It touches nothing of a
  protected job (working, waiting, in review or at a gate) or of a job with a queued or running
  run. It empties the snapshot of an old event but never the newest of its job, so a projection
  still rebuilds, and it never deletes an event. Every step converges, so a pass cut off halfway
  is finished by the next. `TestRetentionKeepsTheDatabaseBounded` shows that an old job holds its
  log and one snapshot, however much its runs printed.
- An event a job cannot take in its state is an `*IllegalError`, not a silent no-op.
- `testdata/decide.golden` lists every state and event. A change to it is a change in behavior.
  Rewrite it with `go test ./internal/jobs -update`, then read the diff.
- No other module writes these tables. A transaction that changes a job and its run takes the
  job's row before the run's, and no statement here reads a run table.
- Queries are written in `store/queries/*.sql` and generated by sqlc ([ADR 0005](../../docs/adr/0005-typed-queries-with-sqlc.md)).
  Run `just generate` after editing one.
- A job's review facts (`pr_opened_at`, `first_review_at`, `human_reviews`) count people only:
  the engine reads them when the pull request merges and skips bots (`readReviews`). Each reply
  or rerun records a `human_touches` row. Running again a job whose pull request merged or
  closed clears these facts and its touches (`ForgetTouches`), so the next pull request is
  measured fresh.

## Tests

- `go test ./internal/jobs` (unit). `TestDecideHoldsOnEveryBoundedSequence` (`search_test.go`) is
  the formal check [`.jidoka/verify/jobs-decide`](../../.jidoka/verify/jobs-decide/SKILL.md): a
  search over event sequences that calls `Decide` and checks its state table, that a resumed gate
  keeps its checkpoint and that a rerun ends active work. Change its properties in the check's
  `SKILL.md` too, and show each still fails on its mutants with `just verify-mutants jobs-decide`.
- `go test ./internal/jobs/store` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL).
  `TestEveryJobProjectsFromItsEventsAlone` drives jobs through every event type and compares the
  projection of each log with the live tables. A new event type belongs in its walk.
