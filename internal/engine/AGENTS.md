# internal/engine

The durable orchestrator, which runs each job as a workflow that queues its runs and watches the
pull request they open, and what runners and forges report.

## Owns

- `Durable` (`durable.go`), the one [Orchestrator](../orchestrator/AGENTS.md) adapter, which runs
  each job as a DBOS Transact workflow
  ([ADR 0013](../../docs/adr/0013-durable-execution-with-dbos.md)), and the one step each workflow
  takes, `Engine.Advance` (`advance.go`).
- Assigning runs to runners (`Assign`), why a queued job waits (`Wait`), queue timeouts
  (`queue.go`), leases (`leases.go`), run completion (`Complete`), the pull request watch, PR
  Steward and the merge, linked job triggers and `on_merge`, an eval's candidate snapshot, and
  what a lessons pass reads and records (`lessons.go`).
- The outbox worker (`outbox.go`), which delivers child-job triggers, Jidoka's messages on
  issues, the `notify.webhook` post, what jobs tell their issue trackers, trace spans, and the look
  after a linked job's merge at whether its work is done (`work.go`).
- No table: it works through the jobs, runs, factory and lessons stores. DBOS migrates its own
  tables, in the SQLite file or the `dbos` schema on PostgreSQL, outside the goose history.

## Invariants

- The engine never sets a job's state and never counts retries. It turns what runners and forges
  report into events, fills each `jobs.RunEnded` and `jobs.StewardRequeue` with the pipeline's
  retry policies (`retry.go`), and the jobs store applies [`jobs.Decide`](../jobs/AGENTS.md).
  `advance` is the one path a run is queued through, and it queues none before `Job.RetryAt`
  (`retry_test.go`, `durable_test.go`).
- A run gets the reviews the runs of its job before it reported as `prompts/review-history.json`
  (`reviews.go`), and a job's first run gets no such file. They are claims for the next reviewer and
  never reach the hand-off, so they cannot change the verdict the merge reads
  ([ADR 0025](../../docs/adr/0025-a-review-is-told-what-earlier-reviews-found.md), `reviews_test.go`).
- A run keeps the factory, the settings and the project overlay it was queued with. `Reload`
  changes only runs queued after it. Forges and PR Steward's retries are read live
  (`snapshot_test.go`, `retry_test.go`, `overlay_test.go`).
- A run that cannot go out as it was queued is refused, which fails its job: its pipeline or
  merge gate run is gone, it has no run timeout left, no forge token would outlast a step, or
  its checkpoint, lessons input, issue or replayed pull request cannot be read. A job whose
  budget its runs have spent is refused as over budget, and so is one whose project's or
  automation's daily budget the UTC day's ended runs have spent (`dailyOverBudget`,
  `Options.DailyBudgets`; an error reading them refuses the run).
- A job's budget is its pipeline's, with each unit its automation set at creation, or a person set
  on Run again, in place of the pipeline's (`jobBudget`). `Assign` sends what is left of it, and `Complete` restates a `job`
  cap the runner reports against the whole budget and all the job spent (`budget_test.go`).
- The control plane picks the commit of the home repository a run reads and records it on the run
  before the run starts, so no step can choose or forge it. Whoever the job acts for must be able to
  read it. A merge gate run gets none, and an eval job the commit its original's first run had
  (`home.go`, `TestNobodyGetsAHomeTheyMayNotRead`,
  `TestAnEvalJobReadsTheCommitItsOriginalReadAndAMergeGateRunNone`).
- A run in a home repository may read the projects that name it, with one read token for each owner
  and no commit picked, since a step clones the tip. A project whoever the job acts for may not
  read, or that no token can be had for, goes in the request's `Unreadable` and never stops the
  run. `RunToken` asks again, so access that is lost gets no new token. A merge gate run and an
  eval job read none (`projects.go`, `TestARunInAHomeReadsItsProjectsWithOneTokenForEachOwner`,
  `TestAPersonWhoReadsOneProjectGetsOnlyThatOne`, `TestAnEvalJobAndAMergeGateRunReadNoProjects`).
- A linked job of work a job in a home repository planned (its `planner`), in the home or one of its
  projects, reads the home's other projects the same way, and gets `Siblings`: the work's other
  jobs in repositories it may read, each with its branch while its pull request is open. Both are
  read as the run is claimed, so a fix run sees branches the first did not. An ordinary job, a
  merge gate run, an eval job and a linked job of work planned outside a home get neither
  (`TestOnlyALinkedJobOfWorkInAHomeReadsItsSiblings`, `siblings_test.go`).
- Nothing writes for someone who may not. `Start` and `Signal` ask `Options.Access` before they record
  anything. `Assign`, `RunToken`, `Heartbeat` and `guardedPull` ask again about whoever the job acts
  for, and `Assign` refuses a run whose branch moved after the gate's approval that starts it. No
  answer starts and merges nothing, but never ends a run that is going (`access.go`,
  `access_test.go`, [ADR 0024](../../docs/adr/0024-the-forge-decides-who-may-have-jidoka-write.md)).
- `Warm` is the exception to a refusal: no run is refused for it. `Assign` gives it only when the runner's
  hello says `warm_workspaces` and the repository has `.jidoka/setup.yaml` at the tip of its
  default branch, never at a job's branch, and never to an eval job's run, since that tip may
  hold what came after the job's base commit (`TestAnEvalJobsRunGoesOutWithoutWarm`). A setup
  that cannot be read within 5 seconds or does not parse is logged, and the run goes out without
  `Warm` (`warm_test.go`).
- A queued run keeps the time it must be taken by (the pipeline's `queue_timeout`, else
  `server.queue_timeout`, else none), so a reload or a restart never moves it. `queueRun` times
  it out through `jobstore.TimeOutQueue`, so a runner that claimed the run first keeps it
  (`queue_test.go`, `TestADurableQueueTimesOutOnceAcrossARestart`).
- What a run needs of a runner is `runNeeds`, read against the factory the run was queued with.
  `Assign`, the Runners page's `Blocked` and `Wait` all read it, and `Wait` names nothing exactly
  when a free runner that asks takes the run (`wait_test.go`).
- `AssignMany` claims as many runs as a runner asks for in one transaction and builds their run
  requests `requestBuilders` at a time. It returns every run it claimed and could hand over, even
  with an error, so the runs claimed with a refused one still reach the runner. It gives each run as
  soon as its request is built, and a stream claims at most `maxClaimed` at once, so no run waits
  for a long batch
  (`assign_test.go`). `Assign` is `AssignMany` for one run.
- `Assign` reads each project's cap at every claim, and `jobstore.ClaimRuns` holds a run back
  while its project has no free place. A merge gate run belongs to a job that holds its place,
  so it is claimed at the cap (`project_cap_test.go`).
- A run whose lease ran out ends through `jobstore.ExpireLease`, in the transaction that applies
  it to its job. The leader looks for such runs outside any workflow, because a run can outlive
  its job's workflow (`leases.go`).
- An eval job's runs are queued with the candidate snapshot the job keeps, never the current
  factory, and start from `RunRequest.BaseSHA`. Only its merge gate run gets
  `RunRequest.ReplayPR`, so the agent an eval tries never learns where the replayed change is
  (`TestOnlyAnEvalJobsMergeGateRunGetsThePullRequestItReplays`), and `Complete` keeps a holdout
  only from that run, since a step of the run an eval tries could forge one
  (`TestOnlyAnEvalJobsMergeGateRunKeepsItsHeldOutTests`). The engine never merges an eval job's
  pull request and PR Steward never runs it. Once the job ends, `checkPR` closes the pull request
  and deletes its branch, and a look that fails part way tries again, so no eval leaves a pull
  request open or a workflow watching one (`eval_test.go`).
- `actOnComments` runs before `lookAt` in the same look, and an error or a comment that still
  waits ends the look, so checks that pass never merge past a request for changes
  (`comments_test.go`). `Options.Writer` says whom a comment counts as, by the rule every
  write goes by, and the engine asks it about every account and decides nothing itself. A person
  who has the job run again is who it acts for from then on. Which pull requests were read is kept only in
  memory, so a new leader reads each once more.
- A run PR Steward sends to fix a failed check gets its name (`RunRequest.FailedCheck`), and only
  that run's cause counts. `diagnose` (`diagnosis.go`) sends a flaky check back to the watch the
  check failed in, to run again at the same head under ship's rules, and leaves any other cause's
  pull request for a person; the agent's word never merges anything (`diagnosis_test.go`). A rerun
  goes through `guardedPull`, which asks whether whoever the job acts for may still write.
- A fix run never waits long for what its check printed, or fails over it: `checkOutput` gives up after
  `checkOutputTimeout` and logs why (`check_output_test.go`).
- The engine trusts no step about merging. `ship.NewWatch` asks `ship.Blocker` again with the
  project's own auto-merge (`Options.AutoMerges`, off for an eval job), read at the claim, the
  hand-off and every look, and an error reading it merges nothing (`auto_merge_test.go`). The
  merge goes through `guardedPull`, which checks the job is still shipping and names the head commit
  whose checks passed.
- Only a merge gate run hands a pull request over
  ([ADR 0019](../../docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)). `Assign` sends it
  its own part of the pipeline (`runPart`), the head as `RunRequest.HeadSHA`, no checkpoint and
  none of the job's overrides. `Complete` ignores a hand-off from any other run, holds one whose
  head is not the run's or that names none, and drops a checkpoint a merge gate run sends. The
  watch names the run's head whatever the run reported, so a commit a person pushed while the run
  ran gets neither a merge nor a PR Steward run (`merge_rule_test.go`, `merge_gate_test.go`).
  A run starts the linked jobs of only the trigger steps in its own part
  (`TestARunStartsOnlyTheTriggersOfItsOwnSteps`).
- The jobs a trigger step with `from` reports came from a file a step wrote, so `linkedTriggers`
  (`linked.go`) trusts none of them: each must name the job's own repository or a project whose
  home it is, one of the step's `pipelines` with that pipeline's inputs, and there are at most
  `max`. One refused entry starts none of the run's linked jobs and fails the run at the trigger
  step, with no retry and no checkpoint (`TestALinkedJobThatIsRefusedStartsNone`). Each entry's
  place is in its source key (`TestACrashBetweenTwoLinkedJobsStartsEachOnce`).
- An entry's `on_pr` and `on_merge` entries are checked with it, at every depth, and `max` counts
  them. Its linked job keeps them (`jobstore.Later`) and starts them through `laterTriggers`: the
  `on_pr` ones with the run that succeeds with its pull request open, as step triggers, and the
  `on_merge` ones with the pipeline's `on_merge` rules, wherever a merge is seen. Each must still be
  the plan's repository or one of its projects, with a pipeline that still exists, when it starts;
  one that is not is logged and left out (`linked_later_test.go`).
- A run that resumed after a gate which showed a trigger step's file starts that step's jobs only
  when it reports the jobs the gate showed, from the checkpoint the run resumed from. Other jobs,
  or a checkpoint that is gone, fail the run at the trigger step (`approved.go`, `GateTriggers`,
  `TestJobsThatChangedAfterTheGateShowedThemStartNone`).
- No pull request of work across repositories closes its issue: a planning job's and each linked
  job's run get it as `PartOf`, never `Issue`, and a run in a public project gets none of a home
  that is not public, or when the forge does not say (`work.go`,
  `TestAPullRequestOfWorkAcrossRepositoriesNeverClosesItsIssue`). A linked job's merge owes a `work`
  row; `sendWork` owes the planner's forge issue one comment, by a key of its own, once every job
  of the work merged or ended with nothing to change and no trigger row is still owed. A public issue
  names no pull request of a repository that is not public (`work_done_test.go`).
- A notification carries job metadata and the static gate message only, never prompts, gate
  details or agent output, and it never blocks or fails a job (`notify_test.go`). Its `text`
  escapes `&`, `<` and `>`, so nothing it quotes can mention a channel or make a link
  (`TestWebhookTextEscapesSlackControlCharacters`).
- The outbox has one worker, which only the leader runs. It sends a row only while its claim
  outlasts the send, so two processes never send a row at once
  (`TestARowIsSentOnlyWhileItsClaimOutlastsTheSend`, and the formal check
  [`.jidoka/verify/outbox-delivery`](../../.jidoka/verify/outbox-delivery/SKILL.md)).
- A crash between a send and its mark sends the row again, so every sender is idempotent: a
  trigger through its source key, a webhook through `Idempotency-Key`, a tracker call through the
  row's key, and a comment can be posted twice at most (`crash_test.go`).
- Each kind of row has its own pass, so a slow or unreachable target holds up no other kind
  (`TestAStuckCollectorDoesNotDelayAMessage`), and a pass stops claiming after a transient
  failure until the next tick (`TestAKindStopsClaimingAfterATransientFailure`).
- A `tracker` or `trace` sender is registered only while its target is configured, so its rows
  wait untouched until then; a `webhook` row with no `notify.webhook` is delivered as a no-op. A
  job's `tracker` rows go in order, so a merge never overtakes a start that failed. What depends
  on live config is read when the row is sent (`tracker_outbox_test.go`).
- A `trace` sender builds its spans from the stores when it sends, so a repeated send has the
  same span IDs ([ADR 0011](../../docs/adr/0011-job-traces-from-the-outbox.md)). Only what the
  exporter calls `traces.ErrPermanent` ends a row (`TestASpanExportThatIsPermanentEndsTheRow`). A
  run cancelled while it runs still sends its subtree
  (`TestARunCancelledWhileItRunsIsExportedWithItsSteps`). `Assign` names each step's span by the
  step's position, the one the runs store keeps (`traces_test.go`).
- A lessons pass collects its corrections in `advance`, before its run is queued, and never from
  a lessons pass's own jobs. `Complete` records only a succeeded run's report and plans again
  from the store, so the run's word counts only for grouping. An eval of a lessons pass collects
  and records nothing (`lessons_test.go`).

### The durable orchestrator

- A workflow holds no job state. Its one step, `Engine.Advance`, reads the job, does once what
  the job awaits (a run, a person at a gate, or an open pull request) and says how long to wait.
  Nothing else queues a run, times out a queued run or a gate, or looks at a pull request, so
  tests take a step by calling `Advance` themselves.
- Workflow code is deterministic. Between steps, `jobWorkflow` acts only on what the steps
  returned, and every side effect, each store read or write and each forge call, happens inside
  the step. A change to the workflow's code goes behind `dbos.Patch`.
- `durableVersion` is a constant, never DBOS's hash of the binary, so a new binary recovers the
  workflows an old one left. It changes only together with a fresh database
  ([ADR 0002](../../docs/adr/0002-no-backward-compatibility.md)).
- Only the leader runs workflows (`Durable.Run`), and `Run` stops DBOS before it returns, before
  the lease runs out. A new leader recovers the workflows of the last
  (`TestANewLeaderRecoversTheWorkflowsOfTheLast`).
- A job has one workflow at a time: the job's ID is its deduplication ID on the `jobs` queue.
- A store write and its wake are separate transactions. The supervisor (`supervise`), not a wait
  loop, closes the gap: it starts a workflow for each live job that has none, and a workflow that
  no wake reaches looks at its job again after `recheck`
  (`TestADurableJobMovesWhenItsWakeIsLost`).
- A trigger's delivery ends by waking the linked job's workflow, so a crash between making a
  linked job and starting its workflow is repaired when the outbox sends the row again
  (`TestALinkedJobStartsWhenItsTriggerIsSentAgain`,
  `TestAMergeStartsOneLinkedJobUnderTheNextLeader`).
- A workflow ends after `maxSteps` steps, so its history and a recovery's replay stay short. The
  supervisor starts the job's next one.
- The engine records what this process did through `Options.Metrics`, a `metrics.Meter`, never a
  metrics library: `Assign` observes `jidoka_run_claim_seconds` once the claim commits, from the
  run's `queued_at`, `expireLeases` counts `jidoka_runs_lost_total` for each run it ends, and
  `deliverRows` counts each attempt at an outbox row in `jidoka_outbox_attempts_total`, by its kind
  and whether it was delivered, failed or dropped (`metrics_test.go`). Figures about the whole
  database, the outbox's backlog among them, are the control plane leader's.
- With `Options.Metrics`, `New` makes the jobs store's `Observer` the engine's `workMetrics`
  (`work_metrics.go`), which records the work every process commits: runs that ended, their steps,
  their agents' tokens, retries, PR Steward's runs and waits at gates. A pipeline's or step's
  name, a harness, a model and a repository go through a `metrics.Bound`, and only
  `jidoka_runs_ended_total` carries the repository. A runner's second report of a run counts
  nothing (`TestARunThatFailsAStepAndIsRetriedIsCountedOnceForEachReport`).

## Tests

- `go test ./internal/engine` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL). Most
  tests take a job's steps by calling `Advance`. The workflows themselves, with DBOS, a leader and
  its handover, are tested in `durable_test.go` and `durable_trigger_test.go`.
