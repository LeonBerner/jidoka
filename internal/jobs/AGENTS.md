# internal/jobs

A job's lifecycle, and the store that records it.

## Owns

- `internal/jobs`: the job state machine. `Decide(job, event, now)` returns the next job and its
  effects, with no I/O.
- `internal/jobs/store`: the tables `jobs`, `job_entries`, `job_events`, `outbox`,
  `human_touches`, `source_cursors` and `tracker_label_names`, and the transactions that
  change a job and its runs together.
- `internal/jobs/access`: `Checker`, the one answer to whether the forge lets whoever a job acts for
  (`jobs.ActsFor`) have Jidoka write to a repository
  ([ADR 0024](../../docs/adr/0024-the-forge-decides-who-may-have-jidoka-write.md)).
- `internal/jobs/jobstest`: the run ends tests of the jobs store and of insights feed a job
  (`EndedAs`, `RunEnd`).

## Invariants

- `Decide` is the only place a job's state changes. The store records what `Decide` returned,
  and what `OutOfTurn` returns for the end of a run its job does not take. It never decides.
- An event a job cannot take in its state is an `*IllegalError`, not a silent no-op.
- `testdata/decide.golden` lists every state and event. A change to it is a change in behavior.
  Rewrite it with `go test ./internal/jobs -update`, then read the diff.
- `Decide` decides every retry, from the `RetryPolicies` a `RunEnded` carries and the
  `RetryPolicy` a `StewardRequeue` carries (`retry.go`). A lost runner and a run that failed or
  timed out retry up to the policy, then the job fails. A refused run, a run that reported a
  failure, a queue timeout and an automated job at a gate never retry. A retry resumes where the
  run that ended did, from the same checkpoint. A person's turn (`Reply`, `GateApproved`,
  `RunAgain`) and a PR Steward requeue count lost runners, failed runs and usage limits from zero
  (`retry_test.go`).
- A failed run that reported no failure and carries a `RunEnded.UsageLimit` waits for the limit to
  reset (`usage_limit.go`): the job stays working with `Job.UsageLimit` and `RetryAt` set, holding
  no runner, and resumes at the failed step from that run's checkpoint with the run timeout left,
  or, with no checkpoint, runs the run that ended again. It drops no checkpoint and notifies
  nobody. Past the `UsageLimit` policy's retries or `MaxWait` the job fails, and never takes a
  `RunFailed` retry for it. `Job.UsageLimit` is set only with `RetryAt`, and a reply keeps both
  (`usage_limit_test.go`).
- A run that carries `OverBudget` fails its job at once with the `OverBudget` failure, whatever
  the retry policies, and counts no retry. `Job.OverBudget` holds what it went over while the job
  is failed, and goes at its next turn. `Job.Spent` adds each `RunEnded`'s spend, across retries
  and PR Steward's runs; a reply or a `RunAgain` starts it from zero, and a `RunAgain` with a
  `Budget` sets `Job.Budget` (`TestARunOverBudgetIsNeverRetried`,
  `TestAJobsSpendCountsUntilAPersonsTurn`, the formal check's "a run over budget never
  retries").
- `Job.FixingCheck` is the failed check a `StewardRequeue` sent the job's turn to fix, and lasts only
  while that turn does: a person's turn, a review bot's and any state but working or waiting drop it.
  A `RunEnded.Diagnosis` moves the job only when it ends that turn's run, which succeeded with its
  pull request open, back to review with no merge gate run, watching the pull request again only
  with the diagnosis's watch (`diagnosis_test.go`, the formal check's "a diagnosis follows only a
  fix run").
- `access.Request.Reads` asks for read access, for the home repository of a job's project. Every other
  request asks for write access (`TestReadingNeedsOnlyReadAccess`). `access.Checker.ReadFor` says
  which of several repositories a job may read for whoever it acts for, for the projects of a home
  repository: it lets through whom `Check` would without asking a forge, asks about a team member
  as `Readable` does, and leaves out instead of refusing
  (`TestReadForIsWhatAJobMayReadForWhoeverItActsFor`).
- `access.Checker` fails closed: nobody known, no linked account and no answer from the forge are each
  a `*Refusal`, which the audit log gets. `Refusal.Transient` says asking again may help, and only
  `Permanent` refusals end something already going (`access_test.go`).
- A query that lists or counts jobs for a person takes a `jobs.Repos`, whose zero value is none, and
  filters by it in SQL, so pages and totals are of what they may read. `Checker.Readable` makes one and
  fails closed as `Check` does, but a repository it leaves out is no refusal and not in the audit log
  (`read_test.go`, [ADR 0027](../../docs/adr/0027-the-forge-decides-who-may-read-a-repositorys-jobs.md)).
- `Store.Observe` tells a `jobstore.Observer` what the store committed: each run a runner held that
  ended, with its steps (`CompleteRun`, `ExpireLease`), and each job's move, which `record` sees.
  It calls only after the transaction commits, so a report the store refuses tells it nothing, and
  a crash between the commit and the call loses that one call (`observe.go`). The engine's
  observer turns them into metrics, so the store imports no metrics port.
- `Store.StartedBy` reads the starter from the job's first event, which nothing changes. `Job.ActsFor`
  moves to whoever replies or runs the job again, so never take it for the starter.
- A gate's approval keeps the head it covered (`Gate.Head`), and `ApprovedHead` gives it to the engine
  for the next run only.
- A reply never stops a run. A job with no run going runs again at once. Otherwise the reply
  sets `Job.Replied`, which only `Decide` sets and clears, and a run that ends while it is set
  runs the job again from its first step instead of ending it, sending it to review or leaving
  it to the merge gate run (`replyRuns`), so the replies sent during one run lead to one more
  run, which reads them (`reply_test.go`).
- `PRComments` acts on the comments of a pull request and moves `Job.PRReadThrough` past them in
  one event, and no other event moves it, so a crash never acts on a comment twice. A person's
  fix or retry is their turn, as `Reply` and `RunAgain` are. A review bot's fix is a
  `ReviewRequested` retry, and once those are used up its findings go in the log, the merge no
  longer waits on checks, and the pull request is left for a person.
- A run that ends with an open pull request and a `RunEnded.MergeGateHead` leaves the job
  `working` with `Job.MergeGateHead` set, so its next run is the merge gate run at that head
  ([ADR 0019](../../docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)). A job's next run
  starts afresh, resumes from a checkpoint, or is the merge gate run, never two of them
  (`merge_gate_test.go`).
- A job holds one of its project's places (`Job.HoldsPlace`) from the `RunStarted` of a claim
  until it leaves working and waiting, so its retries, its resume after a gate and its merge
  gate run belong to the place it took (`place_test.go`). A job that waits more than an hour for a
  usage limit gives its place up, and its next claim takes one again. `ClaimRuns` counts the places after it
  locks the job, under `LockPlaces`, so claims at once never take more than the cap
  (`TestClaimsAtOnceNeverTakeMoreThanAProjectsCap`,
  `TestBatchClaimsAtOnceTakeEachRunOnceAndKeepTheCap`), and `WaitsForPlace` makes the same test for
  the job page (`places_test.go`).
- `ClaimRuns` gives a runner several runs in one transaction. Locking a job never waits
  (`SKIP LOCKED`), so the one lock a claim waits for is a project's places, and it takes those of
  one project at most: two claims never wait for each other
  (`TestAClaimTakesThePlacesOfOneProjectAtMost`). `ClaimRun` is `ClaimRuns` for one run.
- Every accepted `Decide` returns exactly one `Append`, first, and the store writes it after the
  other effects, in the transaction that saves the job. `job_events` is append-only and each
  job's `seq` has no gap: the store appends only while it holds the job's row. The bodies and
  their versioning rules are in `api/events/v1`
  ([ADR 0007](../../docs/adr/0007-job-event-log.md)).
- Every write to `jobs` or `human_touches` happens in a transaction that appends an event, whose
  snapshot (`job_events.job`) holds the result. A job's projection is the snapshot of its last
  event, so `jidoka admin rebuild-projections` can rebuild both tables from the log alone. A
  migration that adds, renames or drops a column of either table must also rewrite the
  snapshots. `job_entries`, `outbox`, `source_cursors`, `tracker_label_names` and the runs are
  not projections.
- A job's log leaves and enters the database as it is stored (`export.go`). `ImportEvents`
  checks every log before it writes one, builds each job's row by the path a rebuild takes, and
  writes no `outbox` row, so a second import changes nothing (`export_test.go`).
- `Store.OnChange` is called once for each change a transaction made, only after it commits and
  never on rollback. A write to a job's log or a run's lifecycle marks the transaction in the
  same place, so a new write path cannot forget the stream
  ([ADR 0008](../../docs/adr/0008-live-updates-over-connect-streams.md)). The hook only says
  "this committed": the store owns no fan-out, and a hook returns at once.
- Every message Jidoka sends outside itself is an `outbox` row, written in the transaction that
  appends the event that causes it, so a crash never loses one and a rolled-back event leaves
  none (`outbox.go`). `record` writes the rows after `appendEvent`, because a row's key is built
  from the event's `seq`, and a second write of the same effect adds none. The store only claims,
  marks and retries rows; the [engine](../engine/AGENTS.md) delivers them. A retry or a drop
  writes only while the row's `next_attempt_at` is still the claim it came from
  (`TestALateRetryOrDropLeavesTheNextClaimStanding`).
- A linked job's merge owes a `work` row, by its job's key, which the engine sends by looking at
  whether the work is done. Then it owes the planner's issue one `message` row with a key of its own
  (`OweComment`), the one row written by a delivery and not with an event: the merge that caused it
  is already in the log, and the key keeps a second look from owing another.
- A `webhook` row's payload holds the job's metadata and the gate's static message, never its
  prompt, details or output. A `tracker` row is written only for a job that came from a tracker,
  and `CreateJob` writes the one for a new job's start, because creation is not an event
  `Decide` takes. A payload holds nothing that depends on live config, which is read when the
  row is sent.
- `Decide` returns a `Trace` only for a job with a `TraceID`, which `CreateJob` sets while
  `SetTracing(true)` ([ADR 0011](../../docs/adr/0011-job-traces-from-the-outbox.md)). A run a
  person cancelled while it ran never moves its job, so `CompleteRun` and `ExpireLease` record
  what `OutOfTurn` returns for it: the run's `Trace` and no event, keyed by the run
  (`TestARunCancelledWhileItRunsOwesItsSubtreeOnce`).
- An eval job (`Job.Eval`, source `eval`) makes every move any job makes, but `Decide` drops its
  effects that reach outside Jidoka (`StartLinked`, `Notify` and `Tell`) and never sets its
  `Shipping`, so nothing waits to merge it (`TestAnEvalJobMovesAlikeAndReachesNothingOutside`).
  Only an eval job keeps a factory snapshot and a base commit, and it gets no issue to post on
  (`eval_test.go`).
- `ApplyRetention` ages out each kind of data on its own clock
  ([ADR 0012](../../docs/adr/0012-retention-by-kind-of-data.md)). It touches nothing of a job
  that is working, waiting, in review or at a gate, or that has a queued or running run. It
  never deletes an event, and never empties the newest snapshot of a job, so a projection still
  rebuilds. Every step converges, so the next pass finishes one cut off halfway
  (`TestRetentionKeepsTheDatabaseBounded`).
- No other module writes these tables. A transaction that changes a job and its run takes the
  job's row before the run's, and no statement here reads a run table.
- One merge gate verdict at a time waits for what a person does with the pull request
  (`Job.MergeGateAt`), and the first answer adds it to `Job.Agreement` (`agreement.go`). What Jidoka
  or a bot did, and a merge nobody can tell a person changed, are no answer. `Job.Agreement` covers
  every turn of the job, so running it again keeps it (`agreement_test.go`).
- A job's review facts (`pr_opened_at`, `first_review_at`, `human_reviews`) count people only,
  never bots. Running again a job whose pull request merged or closed clears them and its
  `human_touches` (`ForgetTouches`), so the next pull request is measured fresh.

## Tests

- `go test ./internal/jobs` (unit). `TestDecideHoldsOnEveryBoundedSequence` (`search_test.go`) is
  the formal check [`.jidoka/verify/jobs-decide`](../../.jidoka/verify/jobs-decide/SKILL.md).
  Change its properties in the check's `SKILL.md` too, and show each still fails on its mutants
  with `just verify-mutants jobs-decide`.
- `go test ./internal/jobs/access` (unit).
- `go test ./internal/jobs/store` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL).
  `TestEveryJobProjectsFromItsEventsAlone` drives jobs through every event type and compares the
  projection of each log with the live tables. A new event type belongs in its walk.
