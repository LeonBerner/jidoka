# internal/engine

The durable orchestrator, which runs each job as a workflow that queues its runs and watches the
pull request they open, and what runners and forges report.

## Owns

- `internal/engine`: the [Orchestrator](../orchestrator/AGENTS.md), `Durable` (`durable.go`),
  which runs each job as a DBOS Transact workflow
  ([ADR 0013](../../docs/adr/0013-durable-execution-with-dbos.md)), and the one step each workflow
  takes, `Engine.Advance` (`advance.go`), with the store commands it wraps (`orchestrator.go`). Also
  assigning runs to runners, why a queued job waits (`Wait`) and its queue timeout
  (`queue.go`), leases and heartbeats, run completion, linked
  job triggers and `on_merge`, PR Steward and the merge of a handed-over pull request, the
  factory snapshot each run keeps, an eval's candidate snapshot, and the worker that delivers the outbox: child-job
  triggers, Jidoka's messages on issues, the `notify.webhook` post, what jobs tell their
  issue trackers and trace spans. Also what a
  lessons pass reads and records (`lessons.go`): the corrections it collects before its run is
  queued, its input at `Assign`, and the plan `Complete` records.
  It owns no table: it works through the jobs store, the runs store, the factory store and the
  lessons store.
  DBOS creates and migrates its own tables in Jidoka's database: in the SQLite file, or in the
  `dbos` schema on PostgreSQL. They are outside the goose history.

## Invariants

- The engine never sets a job's state. It turns what runners and forges report into events, and
  the jobs store applies [`jobs.Decide`](../jobs/AGENTS.md).
- A run keeps the factory and settings it was queued with. `Reload` changes only runs queued
  after it, and a run's end retries as the factory it was queued with says. Forges and PR
  Steward's retries are live: the steward reads the current factory's `retry.checks_failed`
  over the live `github.steward_retries` at each look. `snapshot_test.go` and `retry_test.go`
  check this.
- A run carries its job's project overlay and no other: `Assign` sends `FilesFor(job.Repo)` of
  the factory the run was queued with, so a reload never changes a queued run's overlay
  (`overlay_test.go`).
- `Assign` gives a run `Warm` only when the runner's hello says `warm_workspaces` and the
  repository has `.jidoka/setup.yaml` at the tip of its default branch, never at a job's branch.
  An eval job's run never gets it, since that tip may hold what came after the job's base commit
  (`TestAnEvalJobsRunGoesOutWithoutWarm`).
  It reads the setup and its key files through the forge within 5 seconds, and remembers what it
  read at each repository's last tip (`warm.go`). The key is a hash of the repository, the setup
  file and its key files' blob IDs, so it changes with them and with no other commit. A read
  that fails, takes too long or finds a setup that does not parse is logged, and the run goes out
  without `Warm`. No run is refused for one (`warm_test.go`).
- The engine never counts retries. It fills each `jobs.RunEnded` and `jobs.StewardRequeue` with
  the pipeline's retry policies (`retry.go`, with the defaults in `defaultRetry`), and
  `jobs.Decide` says whether the job runs again and when (`Job.RetryAt`). `advance`, the one
  path a run is queued through, queues none before `RetryAt`, and `queueRun` waits until then, or
  `recheck` if that is sooner (`retry_test.go`, `durable_test.go`).
- A run waits for a runner at most its pipeline's `queue_timeout`, or `Options.QueueTimeout`
  (`server.queue_timeout`), and without limit when neither is set. `advance` queues every run,
  of every kind, with it, and the run keeps the time it must be taken by, so a reload or a restart
  never moves it. Once that passes, `queueRun` times the run out through `jobstore.TimeOutQueue`,
  which takes the job's row as a claim does and cancels the run only while it is queued, so a
  runner that claimed it first keeps it (`queue_test.go`,
  `TestADurableQueueTimesOutOnceAcrossARestart`). The job fails with the first reason `Wait`
  gives.
- What a run needs of a runner is `runNeeds`, read against the factory the run was queued with:
  the labels, the isolation and the harnesses of the run's part (`runPart`). A run claimed only
  to fail needs nothing. `Assign` takes a run only when the asking runner lacks none of it, the
  Runners page's `Blocked` groups the runs no online runner has it for, and `Wait`, which the job
  page reads, names why a job has no runner: no runner online, what the closest one lacks, an
  eval candidate not read yet, the project's cap (`jobstore.WaitsForPlace`, the test a claim
  makes), every runner that could take it busy, or a retry's backoff. `Wait` names nothing
  exactly when a free runner that asks takes the run (`wait_test.go`).
- `Assign` reads each project's cap at every claim (`Options.ProjectCaps`, which the control
  plane builds from `config.yaml`'s `projects` and the projects added in the web app) and hands
  it to `jobstore.ClaimRun`, which holds back a run of a job with no place while its project's
  jobs hold every one. A merge gate run belongs to a job that holds its place, so it is claimed
  at the cap (`project_cap_test.go`). A run that waits for its project's cap past its queue
  timeout fails its job, which names the cap (`Wait`).
- A run whose lease ran out ends through `jobstore.ExpireLease`, as a run whose runner was
  lost, in the transaction that applies it to its job, so its job retries as after any lost
  runner (`leases.go`). The leader looks for such runs every second, outside any workflow,
  because a run can outlive its job's workflow: a job cancelled while its runner is gone has no
  workflow, yet its run still holds a slot until its lease runs out.
- An eval job's runs are queued with the candidate snapshot the job keeps, never the current
  factory; an eval run whose candidate cannot be read is refused. It starts from its base
  commit (`RunRequest.BaseSHA`). Only its merge gate run gets `RunRequest.ReplayPR`, the number
  of the pull request that merged the work of the job it replays, which `Assign` reads from the
  jobs store, so the agent an eval tries never learns where that change is
  (`TestOnlyAnEvalJobsMergeGateRunGetsThePullRequestItReplays`). `Complete` refuses a holdout no
  `jidoka holdout` could write and keeps one only from an eval job's merge gate run, since a
  step of the run an eval tries could forge one (`TestOnlyAnEvalJobsMergeGateRunKeepsItsHeldOutTests`). A candidate (`Candidate`) has auto-merge off. `jobs.Decide` never lets an eval job
  wait on its checks, so the engine never merges its pull request and PR Steward never runs it
  (`eval_test.go`). Once an eval job ends, the pull request watcher (`checkPR`) closes its pull
  request and deletes its branch (`forge.Close`), then records the pull request closed in the
  same look. An open one first gets a comment that says why. One that a person closed first has
  its branch deleted without a comment. A look that fails part way leaves the pull request open in
  the store, so the next look tries again. No eval leaves a pull request open or a workflow
  watching one.
- The engine trusts no step about merging. `ship.NewWatch` asks `ship.Blocker` again with the
  control plane's own `github.auto_merge`. The merge goes through `guardedPull`, which checks
  the job is still shipping, and names the head commit whose checks passed.
- Only a merge gate run hands a pull request over
  ([ADR 0019](../../docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)). When any other
  run of a pipeline with one ends with an open pull request, `Complete` reads the head from the
  forge and gives it to `jobs.Decide` as `RunEnded.MergeGateHead`. `Assign` sends the merge gate
  run its part of the pipeline (`runPart`), the head as `RunRequest.HeadSHA`, no checkpoint and
  none of the job's overrides, and refuses it when the pipeline no longer has one. `Complete`
  ignores a hand-off from any other run, holds one whose head is not the run's or that names
  none (`merge_rule_test.go`), and drops a checkpoint a merge gate run sends
  (`merge_gate_test.go`). The watch a
  hand-off starts names the run's head whatever head the run reported, so a commit a person
  pushed while the run ran gets neither a merge nor a PR Steward run (`merge_rule_test.go`).
  `Complete` starts the linked jobs of only the trigger steps in the run's own part, so neither
  run starts the other's (`TestARunStartsOnlyTheTriggersOfItsOwnSteps`).
- A notification carries job metadata and the static gate message only, never prompts, gate
  details or agent output, and it never blocks or fails a job (`notify_test.go`). Its `text` is
  Slack markup with `&`, `<` and `>` escaped, so nothing it quotes can mention a channel or make
  a link (`TestWebhookTextEscapesSlackControlCharacters`).
- The outbox has one worker, which only the leader runs (`outbox.go`). It claims due rows by
  moving `next_attempt_at` out by `deliveryHold` in one conditional update, and sends a row only
  while the claim has more than `deliveryTimeout` and `recordMargin` left. The rest of the page
  waits for the next claim, so two processes never send a row at once
  (`TestARowIsSentOnlyWhileItsClaimOutlastsTheSend`, and the formal check
  [`.jidoka/verify/outbox-delivery`](../../.jidoka/verify/outbox-delivery/SKILL.md)). A send
  that succeeds marks the row delivered. One that fails
  records `attempts` and `last_error` and waits 1 s, doubling to 1 h. A permanent failure ends
  the row and keeps its error. A crash between a send and its mark sends the row again once the
  claim runs out, so a trigger is idempotent through its source key, a webhook carries the
  row's key as `Idempotency-Key`, and a comment can be posted twice at most (`crash_test.go`).
  The store's `OnChange` hook calls `Wake`, so a commit that wrote a row is delivered at once.
  Each tick or wake starts one pass for every kind that has none running, so a target that is
  slow or unreachable holds up its own kind and no other past the next tick
  (`TestAStuckCollectorDoesNotDelayAMessage`). A pass claims another page only when every row
  of the last page was delivered or dropped, so an unreachable target is asked once for each row
  of one page, and again at the next tick (`TestAKindStopsClaimingAfterATransientFailure`).
  A kind with no sender is not claimed, and a webhook row with no `notify.webhook` is delivered
  as a no-op.
- A `tracker` row finds its tracker by the job's source and scope (`Options.Trackers` is read at
  each delivery, so a reload applies) and makes the call the milestone names, with the row's key.
  Linear derives a comment ID from the key, so a repeat is refused and counts as sent; GitHub
  Issues and Forgejo comments take no key. The sender is registered only while a tracker is
  configured, so rows wait untouched until one is. A row whose tracker is not among them fails
  with the reason kept, and is retried with backoff. A job's tracker rows go in order: one
  waits for the earlier rows of its job, so a merge never overtakes a start that failed. What
  depends on live config, the pull request's link and the job page's URL, is read when the row
  is sent (`tracker_outbox_test.go`).
- A `trace` row sends spans of a traced job to the OTLP collector (`traces.go`, [ADR
  0011](../../docs/adr/0011-job-traces-from-the-outbox.md)). Its sender is registered only while
  `Options.Traces` is set, so rows wait untouched until then, and a job made while tracing was
  on keeps its trace after it is turned off. The row says which run's subtree, or the job's own
  span with the state and time of the move. The sender reads the job from the jobs store and the
  run and its stages from the runs store when it sends, builds the spans with `internal/traces`
  and exports them, so a repeated send has the same span IDs. A row whose job or run is gone, or
  whose trace ID is unreadable, or that the exporter says is permanent (`traces.ErrPermanent`, such
  as a collector's 400), ends with its error kept (`TestASpanExportThatIsPermanentEndsTheRow`).
  Any other export failure is retried with the outbox's backoff. A run that is cancelled never
  moves its job, but its end still sends its subtree, so a job a person cancels while it runs
  keeps that run in its trace (`TestARunCancelledWhileItRunsIsExportedWithItsSteps`). `Assign`
  gives each step of a traced job's run its span's `traceparent` (`Step.TraceParent`), named by
  the step's position, the same position the runs store keeps (`traces_test.go`).
- A lessons pass is a pipeline with a step whose whole command is `jidoka lessons plan`
  (`runnerv1.IsLessonsPlanStep`). `advance` collects its corrections before its run is queued,
  and an error there backs the workflow off without queuing it. Collecting settles each proposed
  lesson from what the jobs store recorded of its pass's pull request, so a lesson settles
  however long ago that happened, and keeps each merged job's corrections with its read mark in
  one transaction. It never reads a lessons pass's own jobs. `Assign` adds the input to the run's
  files as `runnerv1.LessonsInputFile`, among the read-only prompts. `Complete` records only a
  succeeded run's report, and plans again from the store and the reported groups, so the run's
  word counts only for grouping. An eval of a lessons pass collects and records nothing
  (`lessons_test.go`).
- The engine does not import `internal/controlplane` or the runner side
  (`internal/archtest/imports_test.go`).

### The durable orchestrator

- A workflow holds no job state. Its one step, `Engine.Advance`, reads the job, does once what
  `steps` holds for what the job awaits (`awaiting`: a run, a person at a gate, or an open pull
  request), and says how long to wait. The jobs store and `jobs.Decide` decide what that does to
  the job. The job's remaining timeout budget stays in the store (`remaining_timeout_ms`), not in
  the workflow. Nothing else queues a run, times out a queued run or a gate or looks at a pull
  request, so tests take a step by calling `Advance` themselves.
- Workflow code is deterministic. Between steps, `jobWorkflow` acts only on what the steps
  returned: it ends, waits in `dbos.Recv` with the step's wait, or backs off after a failed step.
  Every side effect, each read and write of a store and each forge call, happens inside the step.
  A change to the workflow's code goes behind `dbos.Patch`.
- `durableVersion` is a constant, never DBOS's hash of the binary, so a new binary recovers the
  workflows an old one left. It changes only together with a fresh database
  ([ADR 0002](../../docs/adr/0002-no-backward-compatibility.md)).
- Only the leader runs workflows (`Durable.Run`), as the one executor `durableExecutor`. A new
  leader recovers the workflows of the last (`TestANewLeaderRecoversTheWorkflowsOfTheLast`), and
  `Run` stops DBOS before it returns, before the lease runs out. Beside the workflows, the leader
  runs the supervisor, expires leases and delivers the outbox.
- A job has one workflow at a time: the job's ID is its deduplication ID on the `jobs` queue.
  `wake` enqueues one with that ID and sends a wake to the one the job had. Start, Signal and
  Cancel wake the job after their store command, and the engine does after `Complete` or a
  refused run moves a job and after a run loses its lease (`jobChanged`). Every process wakes
  through its own DBOS context, which it never launches.
- A store write and its wake are separate transactions. The supervisor (`supervise`), not a
  wait loop, closes the gap: at launch and every PR interval it starts a workflow for each live
  job (`jobstore.LiveJobs`) that has none, without a wake. A workflow that no wake reaches looks
  at its job again after `recheck` (`TestADurableJobMovesWhenItsWakeIsLost`).
- A trigger's delivery ends by waking the linked job's workflow, keyed by the linked job's ID,
  whichever delivery made the job. So a crash between making a linked job and starting its
  workflow is repaired when the outbox sends the row again, without waiting for the supervisor
  (`TestALinkedJobStartsWhenItsTriggerIsSentAgain`, `TestAMergeStartsOneLinkedJobUnderTheNextLeader`).
- A workflow ends after `maxSteps` steps, so its history and a recovery's replay stay short; the
  supervisor starts the job's next one within a PR interval.
- `Assign` refuses a run it claimed, and so fails its job, when the run cannot go out as queued:
  its pipeline or merge gate run is gone, its timeout budget is spent, no forge token can be made
  for its repository or the token would not outlast a step, or its checkpoint, lessons input,
  issue or replayed pull request cannot be read. `advance` fails a job with `jobs.CannotRun`
  before it queues a run when its pipeline, or an eval job's candidate, is gone.

## Tests

- `go test ./internal/engine` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL). Most
  tests take a job's steps by calling `Advance`. The workflows themselves, with DBOS, a leader and
  its handover, are tested in `durable_test.go` and `durable_trigger_test.go`.
