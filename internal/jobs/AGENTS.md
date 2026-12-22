# internal/jobs

This module holds a job's lifecycle and the store that records it. `Decide` says how a job moves,
and the store writes what `Decide` returned.

## Owns

| Package | What it owns |
| --- | --- |
| `internal/jobs` | The job state machine. `Decide(job, event, now)` returns the next job and its effects, with no I/O. |
| `internal/jobs/store` | The tables `jobs`, `job_entries`, `job_events`, `outbox`, `human_touches`, `source_cursors` and `tracker_label_names`, and the transactions that change a job and its runs together. |
| `internal/jobs/access` | `Checker`, the one answer to whether the forge lets whoever a job acts for (`jobs.ActsFor`) have Jidoka write to a repository ([ADR 0024](../../docs/adr/0024-the-forge-decides-who-may-have-jidoka-write.md)). |
| `internal/jobs/jobstest` | The run ends (`EndedAs`, `RunEnd`) that the tests of the jobs store and of insights feed to a job. |

## Invariants

### The state machine

- `Decide` is the only place where a job's state changes. The store records what `Decide`
  returned. It also records what `OutOfTurn` returns for the end of a run that its job does not
  take. The store never decides (`TestDecideMatchesTheGoldenTable`).
- An event that a job cannot take in its state is an `*IllegalError`, not a silent no-op
  (`decide_test.go`).
- `testdata/decide.golden` lists every state and event, so a change to it is a change in behavior.
  Rewrite it with `go test ./internal/jobs -update`, then read the diff
  (`TestDecideMatchesTheGoldenTable`).
- An eval job (`Job.Eval`, source `eval`) makes every move that any job makes. `Decide` drops its
  effects that reach outside Jidoka: `StartLinked`, `Notify` and `Tell`. It never sets the job's
  `Shipping`, so nothing waits to merge it (`TestAnEvalJobMovesAlikeAndReachesNothingOutside`).
- Only an eval job keeps a factory snapshot. Only an eval job and a forked job keep a base commit.
  Neither gets an issue to post on (`eval_test.go`).
- A forked job (`Job.ForkOf`) has no parent and no linked jobs to start later. Those belong to the
  job that it was forked from (`TestAForkedJobTakesNothingThatBelongsToTheFirst`).

### Retries

- `Decide` decides every retry (`retry.go`). It reads the `RetryPolicies` that a `RunEnded`
  carries, and the `RetryPolicy` that a `StewardRequeue` carries (`retry_test.go`).
- A lost runner, and a run that failed or timed out, retry up to the policy. Then the job fails
  (`retry_test.go`).
- These never retry: a refused run, a run that reported a failure, a queue timeout, and an
  automated job at a gate (`retry_test.go`).
- A retry resumes where the run that ended did, from the same checkpoint
  (`TestARetryStartsWhereTheFailedRunStarted`).
- A person's turn (`Reply`, `GateApproved`, `GateSentBack`, `RunAgain`) counts lost runners, failed runs and usage
  limits from zero. A PR Steward requeue does the same (`retry_test.go`).

### Usage limits

- A failed run can report no failure and carry a `RunEnded.UsageLimit`. Then the job waits for the
  limit to reset (`usage_limit.go`, `usage_limit_test.go`).
- While it waits, the job stays working with `Job.UsageLimit` and `RetryAt` set, and holds no
  runner. It drops no checkpoint and notifies nobody (`usage_limit_test.go`).
- After the wait, the job resumes at the failed step from that run's checkpoint, with the run
  timeout that was left. With no checkpoint, it runs again the run that ended
  (`usage_limit_test.go`).
- Past the retries or the `MaxWait` of the `UsageLimit` policy, the job fails. It never takes a
  `RunFailed` retry for the limit (`usage_limit_test.go`).
- `Job.UsageLimit` has a value only when `RetryAt` has one, and a reply keeps both
  (`usage_limit_test.go`).

### Budgets

- A run that carries `OverBudget` fails its job at once with the `OverBudget` failure. This
  happens whatever the retry policies say, and counts no retry (`TestARunOverBudgetIsNeverRetried`,
  the formal check's "a run over budget never retries").
- `Job.OverBudget` holds what the run went over while the job is failed. It goes away at the job's
  next turn (`TestARunOverBudgetIsNeverRetried`).
- `Job.Spent` adds the spend of each `RunEnded`, across retries and PR Steward's runs. A reply, a
  `GateSentBack` or a `RunAgain` starts it from zero. A `RunAgain` with a `Budget` sets `Job.Budget`
  (`TestAJobsSpendCountsUntilAPersonsTurn`).

### Replies, comments and fixes

- A reply never stops a run. A job with no run in progress runs again at once (`reply_test.go`).
- If the job has a run in progress, the reply sets `Job.Replied`, which only `Decide` sets and
  clears. A run that ends while it is set runs the job again from its first step (`replyRuns`).
- That run does not end the job, send it to review or leave it to the merge gate run. The replies
  sent during one run therefore lead to one more run, which reads them (`reply_test.go`).
- `PRComments` acts on the comments of a pull request, and moves `Job.PRReadThrough` past them, in
  one event. No other event moves it, so a crash never acts on a comment twice (`decide_test.go`).
- A person's fix or retry is their turn, as `Reply` and `RunAgain` are. A review bot's fix is a
  `ReviewRequested` retry (`decide_test.go`).
- After the job uses up a review bot's retries, the bot's findings go in the log. Then the merge
  no longer waits on checks, and the pull request stays for a person (`decide_test.go`).
- `Job.FixingCheck` is the failed check that a `StewardRequeue` sent the job's turn to fix. It
  lasts only while that turn does. A person's turn, a review bot's turn, and any state but working
  or waiting drop it (`diagnosis_test.go`).
- A `RunEnded.Diagnosis` moves the job only when it ends that turn's run, and that run succeeded
  with its pull request open. It moves the job back to review with no merge gate run
  (`diagnosis_test.go`).
- After a diagnosis, the job watches the pull request again only with the diagnosis's watch. A
  diagnosis cannot follow any other run (`diagnosis_test.go`, the formal check's "a diagnosis
  follows only a fix run").

### A merge that waits for another job

- `Job.AwaitsMerge` is the job that a job's merge waits for. Only a `ChecksSeen` with `Awaits`
  sets it, and only a `ChecksSeen` without it ends it while the job still waits to merge. The
  engine decides which job, and when that job merged.
- Only a job in review that waits to merge (`Shipping`) has it. Every event that ends that wait,
  a rerun among them, ends this one too. So the wait holds no runner and no place (the formal
  check's "a held merge waits until a look ends the wait").

### A merge that a person sent

- `MergeSent` puts a person's merge from Jidoka on the job (`Job.SentMerge`) before the merge goes
  to the forge. The forge can merge and lose its answer, so the job keeps it in review and after
  the merge is seen. Only `Merged` drops it there. A rerun, a cancel and another pull request
  drop it too (the formal check's "a sent merge lasts until it counts").

### Gates and the merge gate run

- A `GateSentBack` resumes the job from an earlier step, and always from the gate's checkpoint. Its
  message and comments are one entry of the job's log, so the next prompt ends with all of them
  (`sent_back_test.go`).
- A gate's approval keeps the head that it covered (`Gate.Head`). `ApprovedHead` gives that head to
  the engine for the next run only (`TestOnlyTheRunAnApprovalStartsNeedsTheApprovedHead`).
- A run can end with an open pull request and a `RunEnded.MergeGateHead`. That leaves the job
  `working` with `Job.MergeGateHead` set, so its next run is the merge gate run at that head
  ([ADR 0019](../../docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)).
- A job's next run starts afresh, resumes from a checkpoint, or is the merge gate run. It is never
  two of them (`merge_gate_test.go`).
- One merge gate verdict at a time waits for what a person does with the pull request
  (`Job.MergeGateAt`). The first answer adds it to `Job.Agreement` (`agreement.go`,
  `agreement_test.go`).
- What Jidoka or a bot did is no answer. A merge where nobody can tell that a person changed it is
  no answer either. The agreement measures people only (`agreement_test.go`).
- `Job.Agreement` covers every turn of the job, so running the job again keeps it
  (`agreement_test.go`).

### Who started a job, and whom it acts for

- `Store.StartedBy` reads the starter from the job's first event, which nothing changes
  (`TestAJobKeepsWhoStartedItAndHow`).
- `Job.ActsFor` moves to whoever replies or runs the job again. Never take it for the starter.
- A job's review facts (`pr_opened_at`, `first_review_at`, `human_reviews`) count people only,
  never bots (`TestTouchesOfAndFeedbackRoundsReadThePeopleAJobNeeded`).
- When a job whose pull request merged or closed runs again, `ForgetTouches` clears its review
  facts and its `human_touches`. Jidoka then measures the next pull request fresh
  (`TestReplyAfterAMergeForgetsTheMergedPullRequest`).

### Access

- `access.Checker` fails closed. Each of these is a `*Refusal`, which the audit log gets: nobody
  known, no linked account, and no answer from the forge (`access_test.go`,
  `TestNoAnswerFromTheForgeIsARefusal`).
- `Refusal.Transient` says that asking again may help. Only `Permanent` refusals end something
  that is already going, so a forge outage stops no run (`access_test.go`).
- `access.Request.Reads` asks for read access, for the home repository of a job's project. Every
  other request asks for write access (`TestReadingNeedsOnlyReadAccess`).
- `access.Checker.ReadFor` serves the projects of a home repository. It says which of several
  repositories a job can read for whoever it acts for. It leaves a repository out instead of
  refusing (`TestReadForIsWhatAJobMayReadForWhoeverItActsFor`).
- `ReadFor` lets through whom `Check` would let through, without asking a forge. It asks about a
  team member as `Readable` does (`TestReadForIsWhatAJobMayReadForWhoeverItActsFor`).
- A query that lists or counts jobs for a person takes a `jobs.Repos`, whose zero value is none.
  The query filters by it in SQL, so pages and totals hold only what the person can read
  ([ADR 0027](../../docs/adr/0027-the-forge-decides-who-may-read-a-repositorys-jobs.md),
  `TestReposNarrowToOneAndNeverWiden`).
- `Checker.Readable` makes a `jobs.Repos`, and fails closed as `Check` does. A repository that it
  leaves out is no refusal, and the audit log does not get it (`read_test.go`).

### Project places

- A job holds one of its project's places (`Job.HoldsPlace`) from the `RunStarted` of a claim
  until it leaves working and waiting. Its retries, its resume after a gate and its merge gate run
  therefore belong to the place that it took (`place_test.go`).
- A job that waits more than an hour for a usage limit gives its place up. Its next claim takes one
  again (`place_test.go`).
- `ClaimRuns` counts the places after it locks the job, under `LockPlaces`. Claims at once
  therefore never take more than the cap (`TestClaimsAtOnceNeverTakeMoreThanAProjectsCap`,
  `TestBatchClaimsAtOnceTakeEachRunOnceAndKeepTheCap`).
- `ClaimRuns` gives a runner several runs in one transaction. A job lock never waits
  (`SKIP LOCKED`), so the only lock that a claim waits for is the places of a project. A claim
  takes the places of one project at most, so two claims never wait for each other
  (`TestAClaimTakesThePlacesOfOneProjectAtMost`). `ClaimRun` is `ClaimRuns` for one run.
- `WaitsForPlace` makes the same test for the job page (`places_test.go`).

### The event log and the projections

- Every accepted `Decide` returns exactly one `Append`, first. The store writes it after the other
  effects, in the transaction that saves the job ([ADR 0007](../../docs/adr/0007-job-event-log.md),
  `TestEveryAcceptedEventAppendsExactlyOneLogEntryFirst`).
- `job_events` is append-only, and each job's `seq` has no gap. The store appends only while it
  holds the job's row, so two writers cannot take the same `seq`
  (`TestEventsAppendedAtTheSameTimeNeverLeaveAGapOrADuplicate`).
- The bodies of the events and their versioning rules are in `api/events/v1`.
- Every write to `jobs` or `human_touches` happens in a transaction that appends an event. The
  event's snapshot (`job_events.job`) holds the result.
- A job's projection is the snapshot of its last event. `jidoka admin rebuild-projections` can
  therefore rebuild both tables from the log alone
  (`TestRebuildProjectionsRestoresRowsAndTouchesFromTheLog`).
- A migration that adds, renames or drops a column of `jobs` or `human_touches` must also rewrite
  the snapshots. Otherwise a rebuild loses the change.
- `job_entries`, `outbox`, `source_cursors`, `tracker_label_names` and the runs are not
  projections.
- A job's log leaves and enters the database as it is stored (`export.go`). `ImportEvents` checks
  every log before it writes one (`TestImportEventsRefusesALogItCannotProjectAndWritesNoJob`).
- `ImportEvents` builds each job's row by the path that a rebuild takes. It writes no `outbox` row,
  so a second import changes nothing (`export_test.go`).

### Change notices and the observer

- The store calls `Store.OnChange` once for each change that a transaction made. It calls only
  after the commit, and never on rollback (`TestOnChangeIsNeverCalledForARolledBackTransaction`,
  [ADR 0008](../../docs/adr/0008-live-updates-over-connect-streams.md)).
- A write to a job's log or a run's lifecycle marks the transaction in the same place. A new write
  path therefore cannot forget the stream (`TestOnChangeNamesEachCommittedChangeToAJobAndItsRuns`).
- The hook only says "this committed". The store owns no fan-out, and a hook returns at once.
- `Store.Observe` tells a `jobstore.Observer` what the store committed. That is each run that a
  runner held and that ended, with its steps (`CompleteRun`, `ExpireLease`). It is also each move
  of a job, which `record` sees (`observe.go`).
- `Store.Observe` calls only after the transaction commits, so a report that the store refuses
  tells it nothing. A crash between the commit and the call loses that one call (`observe.go`).
- The engine's observer turns these calls into metrics, so the store imports no metrics port.

### The outbox

- Every message that Jidoka sends outside itself is an `outbox` row (`outbox.go`). The store writes
  the row in the transaction that appends the event that causes it. A crash therefore never loses
  a row, and a rolled-back event leaves none.
- `record` writes the rows after `appendEvent`, because a row's key comes from the event's `seq`.
  A second write of the same effect adds no row.
- The store only claims, marks and retries rows. The [engine](../engine/AGENTS.md) delivers them.
- A retry or a drop writes only while the row's `next_attempt_at` is still the claim that it came
  from. A late worker therefore cannot undo the next claim
  (`TestALateRetryOrDropLeavesTheNextClaimStanding`).
- A `webhook` row's payload holds the job's metadata and the gate's static message. It never holds
  the gate's prompt, details or output.
- The store writes a `tracker` row only for a job that came from a tracker
  (`TestAJobThatDidNotComeFromATrackerOwesNoTracker`). `CreateJob` writes the row for a new job's
  start, because creation is not an event that `Decide` takes
  (`TestATrackerJobOwesItsIssueTheStartWhenItIsCreated`).
- A payload holds nothing that depends on live config. Jidoka reads that config when it sends the
  row.
- A linked job's merge owes a `work` row, by its job's key. The engine sends that row by looking
  at whether the work is done. Then it owes the planner's issue one `message` row, with a key of
  its own (`OweComment`).
- That `message` row is the one row that a delivery writes, not an event. The merge that caused it
  is already in the log, and the key keeps a second look from owing another row.
- `Decide` returns a `Trace` only for a job with a `TraceID`. `CreateJob` sets the `TraceID` while
  `SetTracing(true)` holds ([ADR 0011](../../docs/adr/0011-job-traces-from-the-outbox.md),
  `TestOnlyATracedJobOwesSpans`).
- A run that a person cancelled while it ran never moves its job. `CompleteRun` and `ExpireLease`
  record what `OutOfTurn` returns for it: the run's `Trace` and no event, keyed by the run
  (`TestARunCancelledWhileItRunsOwesItsSubtreeOnce`).

### The jobs of a pull request

- `JobsOfPRs` reads `pr_number` and `previous_pr_number`, and never `issue_number`. A job that ran
  again therefore still counts for the pull request that merged before
  (`TestJobsOfPRsFindsTheJobsThatRecordedAPullRequest`). An older pull request of the job is lost.

### Retention and ownership

- `ApplyRetention` ages out each kind of data on its own clock
  ([ADR 0012](../../docs/adr/0012-retention-by-kind-of-data.md)).
- `ApplyRetention` touches nothing of a job in the state `working`, `waiting` or `pr_ready`, or of
  a job at a gate. It
  also touches nothing of a job that has a queued or running run
  (`TestRetentionPrunesBlobsAndKeepsActiveJobs`).
- `ApplyRetention` never deletes an event, and never empties the newest snapshot of a job. A
  projection therefore still rebuilds (`TestRetentionEmptiesOldSnapshotsButEachJobsNewest`).
- Every step of `ApplyRetention` converges, so the next pass finishes a pass that was cut off
  halfway (`TestRetentionKeepsTheDatabaseBounded`).
- No other module writes these tables. A transaction that changes a job and its run takes the
  job's row before the run's row, so two transactions never lock in opposite orders. No statement
  here reads a run table.

## Tests

- `go test ./internal/jobs` is a unit test.
- `TestDecideHoldsOnEveryBoundedSequence` (`search_test.go`) is the formal check
  [`.jidoka/verify/jobs-decide`](../../.jidoka/verify/jobs-decide/SKILL.md). When you change its
  properties, change them in the check's `SKILL.md` too. Show that each property still fails on
  its mutants with `just verify-mutants jobs-decide`.
- `go test ./internal/jobs/access` is a unit test.
- `go test ./internal/jobs/store` is a contract test on SQLite. Set `TEST_POSTGRES_URL` to run it
  on PostgreSQL.
- `TestEveryJobProjectsFromItsEventsAlone` drives jobs through every event type. It compares the
  projection of each log with the live tables. A new event type belongs in its walk.
