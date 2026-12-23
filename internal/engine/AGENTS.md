# internal/engine

The engine is the durable orchestrator. It runs each job as a workflow that queues the job's runs
and watches the pull request that they open. It also turns what runners and forges report into
events.

## Owns

- `Durable` (`durable.go`): the one [Orchestrator](../orchestrator/AGENTS.md) adapter. It runs
  each job as a DBOS Transact workflow
  ([ADR 0013](../../docs/adr/0013-durable-execution-with-dbos.md)). Each workflow takes one
  step, `Engine.Advance` (`advance.go`).
- Runs and runners: `Assign` gives runs to runners, and `Wait` says why a queued job waits. Queue
  timeouts are in `queue.go`, leases in `leases.go`, and run completion is `Complete`.
- Pull requests: the pull request watch, PR Steward and the merge.
- Linked jobs: linked job triggers and `on_merge`.
- Evals and lessons: an eval's candidate snapshot, and what a lessons pass reads and records
  (`lessons.go`).
- The outbox worker (`outbox.go`). It delivers the rows in the table below.
- No table. The engine works through the jobs, runs, factory, lessons and scores stores. DBOS migrates its
  own tables outside the goose history: in the SQLite file, or in the `dbos` schema on PostgreSQL.

| What the outbox worker delivers | Where it goes |
| --- | --- |
| Child-job triggers | A new linked job |
| Jidoka's messages | An issue |
| The `notify.webhook` post | The webhook |
| What a job tells its issue tracker | The tracker |
| Trace spans | The trace collector |
| The look at whether a linked job's work is done, after the linked job merges (`work.go`) | The planner's issue |

## Invariants

### Job state and retries

- The engine never sets a job's state and never counts retries. It turns what runners and forges
  report into events, and the jobs store applies [`jobs.Decide`](../jobs/AGENTS.md)
  (`retry_test.go`).
- The engine fills each `jobs.RunEnded` and `jobs.StewardRequeue` with the pipeline's retry
  policies (`retry.go`, `retry_test.go`).
- `advance` is the one path that queues a run. It queues none before `Job.RetryAt`, so a job that
  waits to retry stays waiting (`retry_test.go`, `durable_test.go`).
- A run keeps the factory, the settings and the project overlay that it was queued with.
  `Reload` changes only the runs that are queued after it, so a run never changes part way. The
  engine reads forges and PR Steward's retries live (`snapshot_test.go`, `retry_test.go`,
  `overlay_test.go`).

### What a run reads

- A run gets the reviews that earlier runs of its job reported, as `prompts/review-history.json`
  (`reviews.go`). A job's first run gets no such file. The reviews are claims for the next
  reviewer. They never reach the hand-off, so they cannot change the verdict that the merge reads
  ([ADR 0025](../../docs/adr/0025-a-review-is-told-what-earlier-reviews-found.md),
  `reviews_test.go`).
- The control plane picks the commit of the home repository that a run reads. It records the
  commit on the run before the run starts, so no step can choose or forge it. Whoever the job acts
  for must be able to read it (`home.go`, `TestNobodyGetsAHomeTheyMayNotRead`).
- A merge gate run gets no home commit. An eval job gets the commit that its original's first
  run had, so the eval reads what the original read
  (`TestAnEvalJobReadsTheCommitItsOriginalReadAndAMergeGateRunNone`).
- A run in a home repository can read the projects that name it. It gets one read token for each
  owner and no picked commit, because a step clones the tip (`projects.go`,
  `TestARunInAHomeReadsItsProjectsWithOneTokenForEachOwner`).
- A project goes in the request's `Unreadable` when whoever the job acts for cannot read it, or
  when Jidoka cannot get a token for it. It never stops the run. `RunToken` asks again, so access
  that is lost gets no new token (`TestAPersonWhoReadsOneProjectGetsOnlyThatOne`).
- A merge gate run and an eval job read no projects
  (`TestAnEvalJobAndAMergeGateRunReadNoProjects`).
- A job in a home repository can plan work across repositories (its `planner`). A linked job of
  that work, in the home or one of its projects, reads the home's other projects the same way.
- That linked job also gets `Siblings`: the work's other jobs in repositories that it can read.
  Each sibling comes with its branch while its pull request is open. The engine reads both as it
  claims the run, so a fix run sees branches that the first run did not
  (`siblings_test.go`).
- These get neither projects nor siblings (`TestOnlyALinkedJobOfWorkInAHomeReadsItsSiblings`):
  - an ordinary job
  - a merge gate run
  - an eval job
  - a linked job of work planned outside a home.
- `Assign` gives `Warm` only when the runner's hello says `warm_workspaces` and the repository has
  `.jidoka/setup.yaml` at the tip of its default branch. It never reads the file at a job's
  branch, so a job cannot change the setup that it runs with.
- `Assign` never gives `Warm` to an eval job's run, because that tip may hold what came after the
  job's base commit (`TestAnEvalJobsRunGoesOutWithoutWarm`).
- `Warm` never refuses a run. If `Assign` cannot read a setup within 5 seconds, it logs the
  problem and the run goes out without `Warm`. A setup that does not parse has the same result
  (`warm_test.go`).

### Refusals and budgets

- The engine refuses a run that cannot go out as it was queued, and the refusal fails its job.
  It refuses a run in these cases:
  - its pipeline or its merge gate run is gone
  - it has no run timeout left
  - no forge token would outlast a step
  - the engine cannot read its checkpoint, its lessons input, its issue or its replayed pull
    request.
- The engine refuses a job as over budget when the job's runs have spent its budget. It also
  refuses a job when the ended runs of the UTC day have spent the daily budget of its project or
  automation (`dailyOverBudget`, `Options.DailyBudgets`). An error that reads them refuses the run.
- A job's budget is its pipeline's budget (`jobBudget`). A unit that its automation set at
  creation, or that a person set on Run again, takes the place of the pipeline's unit.
- `Assign` sends what is left of the budget. `Complete` restates a `job` cap that the runner
  reports against the whole budget and all that the job spent. The runner only sees what is left,
  so the engine adds back the rest (`budget_test.go`).

### Write access

- Nothing writes for someone who cannot write. `Start` and `Signal` ask `Options.Access` before
  they record anything. `Assign`, `RunToken`, `Heartbeat` and `guardedPull` ask again about
  whoever the job acts for, because access can change while a job runs (`access.go`,
  `access_test.go`, [ADR 0024](../../docs/adr/0024-the-forge-decides-who-may-have-jidoka-write.md)).
- `Assign` refuses a run whose branch moved after the approval of the gate that starts it. An
  approval therefore covers only what the person saw (`TestAnApprovalCoversOnlyTheHeadItWasGivenFor`).
- No answer from the forge starts nothing and merges nothing. It never ends a run that already
  started (`access_test.go`).

### The queue and the runners

- A queued run keeps the time by which a runner must take it. The time comes from the pipeline's
  `queue_timeout`, else from `server.queue_timeout`, else there is none. A reload or a restart
  never moves it (`queue_test.go`).
- `queueRun` times a run out through `jobstore.TimeOutQueue`, so a runner that claimed the run
  first keeps it (`TestADurableQueueTimesOutOnceAcrossARestart`).
- `runNeeds` is what a run needs of a runner, read against the factory that the run was queued
  with. `Assign`, the Runners page's `Blocked` and `Wait` all read it.
  `Wait` names nothing exactly when a free runner that asks would take the run (`wait_test.go`).
- `AssignMany` claims as many runs as a runner asks for, in one transaction. It builds the requests
  of the runs `requestBuilders` at a time, and gives each run when its request is ready.
- `AssignMany` gives every run that it claimed and can hand over, even with an error. So the runs
  claimed with a refused run still reach the runner (`assign_test.go`).
- A stream claims at most `maxClaimed` runs at once, so no run waits behind a long batch. `Assign`
  is `AssignMany` for one run.
- `Assign` reads each project's cap at every claim, and `jobstore.ClaimRuns` holds a run back while
  its project has no free place. A merge gate run belongs to a job that holds its place, so a
  runner can claim it at the cap (`project_cap_test.go`).
- A run whose lease ran out ends through `jobstore.ExpireLease`, in the transaction that applies
  it to its job. The leader looks for such runs outside any workflow, because a run can outlive
  its job's workflow (`leases.go`).

### Eval jobs

- The engine queues an eval job's runs with the candidate snapshot that the job keeps, never with
  the current factory. The runs start from `RunRequest.BaseSHA`, so the eval replays the original
  change's start (`eval_test.go`).
- Only an eval job's merge gate run gets `RunRequest.ReplayPR`. The agent that the eval tries
  never learns where the replayed change is
  (`TestOnlyAnEvalJobsMergeGateRunGetsThePullRequestItReplays`).
- `Complete` keeps a holdout only from the merge gate run, because a step of the run that the eval
  tries could forge one (`TestOnlyAnEvalJobsMergeGateRunKeepsItsHeldOutTests`).
- The engine never merges an eval job's pull request, and PR Steward never runs on it. Once the
  job ends, `checkPR` closes the pull request and deletes its branch. A look that fails part way
  tries again, so no eval leaves a pull request open or a workflow that watches one
  (`eval_test.go`).

### Forked jobs

- A forked job's run gets the commit to start from as `RunRequest.StartSHA`, never as `BaseSHA`. Its
  steps diff against the base branch, so a later merge of that branch is not part of its change
  (`TestAForkedJobsRunStartsAtItsCommitAndDiffsAgainstTheBaseBranch`).
- The engine never merges a forked job's pull request. PR Steward runs on it as on any other
  (`TestMergeRuleTheControlPlaneMergesByItsOwnRules`).

### Pull requests and merges

- `lookUpPR` finds the pull request of a job by its branch and its base. A pull request from the
  same branch into another base is never the job's
  (`TestAPullRequestIntoAnotherBaseIsNeverTheJobs`).
- The pull request that the job recorded stays the job's after a person changes its base, while
  its head is the job's branch. An open pull request into the job's base comes before a recorded
  one that is not open (`pull_lookup_test.go`). `ship` goes by the same rule in a step, with the
  number in `RunRequest.PullRequest`.
- `actOnComments` runs before `lookAt` in the same look. An error, or a comment that still waits,
  ends the look. Checks that pass therefore never merge past a request for changes
  (`comments_test.go`).
- `Options.Writer` says whom a comment counts as, by the rule that every write goes by. The engine
  asks it about every account and decides nothing itself. A person who has the job run again is
  whom the job acts for from then on (`comments_test.go`).
- The engine keeps only in memory which pull requests it read, so a new leader reads each one
  once more.
- A merged pull request whose watch waited in a merge queue goes to `lookAt` first. Then a merge
  by the queue at the queued head counts as Jidoka's, and `checkPR` never records it as a merge on
  the forge (`TestAMergeByTheQueueThatJidokaQueuedIsJidokas`). A watch with a merge that got no
  answer does the same (`TestAMergeWhoseAnswerIsLostIsJidokas`).
- A run that PR Steward sends to fix a failed check gets the check's name
  (`RunRequest.FailedCheck`). Only that run's cause counts (`diagnosis_test.go`).
- `diagnose` (`diagnosis.go`) sends a flaky check back to the watch that the check failed in. The
  watch runs the check again at the same head under ship's rules. `diagnose` leaves a pull request
  with any other cause for a person (`diagnosis_test.go`).
- The agent's word never merges anything (`diagnosis_test.go`). A rerun goes through
  `guardedPull`, which asks whether whoever the job acts for can still write.
- A fix run never waits long for what its check printed, and never fails over it. `checkOutput`
  gives up after `checkOutputTimeout` and logs why (`check_output_test.go`).
- The engine trusts no step about merging. `ship.NewWatch` asks `ship.Blocker` again with the
  project's own auto-merge (`Options.AutoMerges`), which is off for an eval job and a forked job. It
  reads the setting at the claim, the hand-off and every look (`auto_merge_test.go`).
- An error that reads the auto-merge setting merges nothing (`auto_merge_test.go`). The merge goes
  through `guardedPull`. `guardedPull` checks that the job is still shipping, and names the head
  commit whose checks passed.
- Only a merge gate run hands a pull request over
  ([ADR 0019](../../docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)). `Assign` sends it
  its own part of the pipeline (`runPart`) and the head as `RunRequest.HeadSHA`. It sends no
  checkpoint and none of the job's overrides (`merge_gate_test.go`).
- `Complete` ignores a hand-off from any other run. It holds a hand-off whose head is not the
  run's, or that names no head. It drops a checkpoint that a merge gate run sends
  (`merge_rule_test.go`, `merge_gate_test.go`).
- The watch names the run's head, whatever the run reported. A commit that a person pushed while
  the run ran therefore gets neither a merge nor a PR Steward run (`merge_rule_test.go`).

### Linked jobs and work across repositories

- A run starts the linked jobs of only the trigger steps in its own part of the pipeline
  (`TestARunStartsOnlyTheTriggersOfItsOwnSteps`).
- An `on_merge` entry with a `sample` starts its linked job for only that share of parent jobs.
  `TriggerSpec.Samples` chooses by a hash of the parent job's ID and the target pipeline, never by
  the entry's place in the list. A retry or a reload therefore never changes the choice
  (`TestASampleStartsItsShareOfJobsAndAlwaysTheSameOnes`,
  `TestOnMergeStartsOnlyTheEntriesWhoseSampleTakesTheJob`).
- A trigger step with `from` reports jobs from a file that a step wrote, so `linkedTriggers`
  (`linked.go`) trusts none of them. Each entry must name the job's own repository, or a project
  whose home it is. It must also name one of the step's `pipelines`, with that pipeline's inputs.
  There can be at most `max` entries.
- One refused entry starts none of the run's linked jobs. It fails the run at the trigger step,
  with no retry and no checkpoint (`TestALinkedJobThatIsRefusedStartsNone`).
- Each entry's place is in its source key, so a crash never starts a linked job twice
  (`TestACrashBetweenTwoLinkedJobsStartsEachOnce`).
- The engine checks an entry's `on_pr` and `on_merge` entries with the entry, at every depth, and
  `max` counts them. The linked job keeps them (`jobstore.Later`), and `laterTriggers` starts them
  (`linked_later_test.go`).
- The engine starts the `on_pr` entries as step triggers, with the run that succeeds with its pull
  request open. It starts the `on_merge` entries with the pipeline's `on_merge` rules, wherever it
  sees a merge (`linked_later_test.go`).
- When each later entry starts, it must still name the plan's repository or one of its projects,
  with a pipeline that still exists. The engine logs an entry that does not, and leaves it out
  (`linked_later_test.go`).
- A job that an `on_pr` entry started merges only after its parent merged. `mergeOrder`
  (`merge_order.go`) reads the order from the job's request key and `ParentJobID`, never from a
  run. When the checks pass first, `lookAt` records `Job.AwaitsMerge` and stops. While the parent
  did not merge, it makes no more looks at the checks
  (`TestMergeRuleALinkedJobStartedOnPRMergesOnlyAfterTheJobThatStartedIt`).
- The waiting job fails with its pull request open when its parent cannot merge any more. That is
  when the parent's pull request closed, or the parent was cancelled, failed or ended with no merge
  (`TestAJobStartedOnPRFailsWhenTheJobThatStartedItCannotMerge`).
- The parent's merge, close or cancel wakes each job that waits for it (`wakeAwaiting`). Any other
  end of the parent reaches the waiting job at its next look.
- `checkPR` can see a merged pull request while the job keeps a merge that a person sent. When the
  pull request merged at that merge's head, the engine records the person's merge (`Merged`)
  before the job takes the merge. A merge whose answer the forge lost then counts as theirs
  (`TestAMergeWhoseReadBackFailsCountsOnceItIsSeen`).
- A run can resume after a gate that showed a trigger step's file. That run starts the step's
  jobs only when it reports the jobs that the gate showed, from the checkpoint that it resumed
  from. Other jobs, or a checkpoint that is gone, fail the run at the trigger step (`approved.go`,
  `GateTriggers`, `TestJobsThatChangedAfterTheGateShowedThemStartNone`).
- No pull request of work across repositories closes its issue. A planning job's run and each
  linked job's run get the issue as `PartOf`, never as `Issue`
  (`TestAPullRequestOfWorkAcrossRepositoriesNeverClosesItsIssue`).
- A run in a public project gets no issue of a home that is not public. It also gets none when the
  forge does not say whether the home is public, so a private issue never leaks (`work.go`).
- A linked job's merge owes a `work` row. `sendWork` owes the planner's forge issue one comment,
  by a key of its own. It posts the comment once every job of the work merged or ended with
  nothing to change, and no trigger row is still owed (`work_done_test.go`).
- A public issue names no pull request of a repository that is not public (`work_done_test.go`).

### The outbox

- A notification carries job metadata and the static gate message only. It never carries
  prompts, gate details or agent output, and it never blocks or fails a job (`notify_test.go`).
- A notification's `text` escapes `&`, `<` and `>`, so nothing that it quotes can mention a
  channel or make a link (`TestWebhookTextEscapesSlackControlCharacters`).
- The outbox has one worker, and only the leader runs it. The worker sends a row only while its
  claim outlasts the send. Two processes therefore never send a row at once
  (`TestARowIsSentOnlyWhileItsClaimOutlastsTheSend`, the formal check
  [`.jidoka/verify/outbox-delivery`](../../.jidoka/verify/outbox-delivery/SKILL.md)).
- A crash between a send and its mark sends the row again, so every sender is idempotent. A
  trigger is idempotent through its source key, a webhook through `Idempotency-Key`, and a tracker
  call through the row's key. A comment can appear twice at most (`crash_test.go`).
- Each kind of row has its own pass, so a slow or unreachable target holds up no other kind
  (`TestAStuckCollectorDoesNotDelayAMessage`). A pass stops claiming after a transient failure
  until the next tick (`TestAKindStopsClaimingAfterATransientFailure`).
- The outbox registers a `tracker` or `trace` sender only while its target is configured. Until
  then, its rows wait untouched. The outbox delivers a `webhook` row with no `notify.webhook` as a
  no-op (`tracker_outbox_test.go`).
- A job's `tracker` rows go in order, so a merge never overtakes a start that failed. A sender
  reads what depends on live config when it sends the row (`tracker_outbox_test.go`).
- A `trace` sender builds its spans from the stores when it sends, so a repeated send has the same
  span IDs ([ADR 0011](../../docs/adr/0011-job-traces-from-the-outbox.md)). Only what the exporter
  calls `traces.ErrPermanent` ends a row (`TestASpanExportThatIsPermanentEndsTheRow`).
- A run that someone cancels while it runs still sends its subtree
  (`TestARunCancelledWhileItRunsIsExportedWithItsSteps`). `Assign` names each step's span by the
  step's position, the one that the runs store keeps (`traces_test.go`).

### Lessons passes

- A lessons pass collects its corrections in `advance`, before `advance` queues its run. It never
  collects them from a lessons pass's own jobs (`lessons_test.go`).
- `Complete` records only a succeeded run's report, and plans again from the store. The run's word
  counts only for grouping (`lessons_test.go`).
- An eval of a lessons pass collects and records nothing (`lessons_test.go`).

### Scores

- `Complete` keeps a run's score only when a merge started its job (`scores.go`). A job therefore
  never scores its own work (`TestOnlyAJobThatAMergeStartedKeepsAScore`).
- The scored job must be in the scorer job's repository, because whoever reads that repository reads
  the summary.
- The engine writes no event to the scored job
  (`TestAScoreIsKeptAndLeavesTheScoredJobAsItWas`).
- The engine keeps the score before it ends the run. After a crash between the two, the runner sends
  the completion again, and the same row takes the score.

### The durable orchestrator

- A workflow holds no job state. Its one step, `Engine.Advance`, reads the job and does once what
  the job awaits. That is a run, a person at a gate, or an open pull request. Then the step says
  how long to wait (`durable_test.go`).
- Nothing but `Advance` queues a run, times out a queued run or a gate, or looks at a pull
  request. Tests therefore take a step by calling `Advance` themselves.
- Workflow code is deterministic, because DBOS replays it on recovery. Between steps, `jobWorkflow`
  acts only on what the steps returned. Every side effect happens inside the step: each store read
  or write, and each forge call. A change to the workflow's code goes behind `dbos.Patch`.
- `durableVersion` is a constant, never DBOS's hash of the binary, so a new binary recovers the
  workflows that an old one left. It changes only together with a fresh database
  ([ADR 0002](../../docs/adr/0002-no-backward-compatibility.md)).
- Only the leader runs workflows (`Durable.Run`). `Run` stops DBOS before it returns, before the
  lease runs out. A new leader recovers the workflows of the last one
  (`TestANewLeaderRecoversTheWorkflowsOfTheLast`).
- A job has one workflow at a time, because the job's ID is its deduplication ID on the `jobs`
  queue (`durable_test.go`).
- A store write and its wake are separate transactions. The supervisor (`supervise`), not a wait
  loop, closes the gap. It starts a workflow for each live job that has none. A workflow that no
  wake reaches looks at its job again after `recheck` (`TestADurableJobMovesWhenItsWakeIsLost`).
- A trigger's delivery ends by waking the linked job's workflow. A crash can come between making
  a linked job and starting its workflow. The outbox then repairs it when it sends the row again
  (`TestALinkedJobStartsWhenItsTriggerIsSentAgain`,
  `TestAMergeStartsOneLinkedJobUnderTheNextLeader`).
- A workflow ends after `maxSteps` steps, so its history and a recovery's replay stay short. The
  supervisor starts the job's next workflow (`durable_test.go`).

### Metrics

- The engine records what this process did through `Options.Metrics`, a `metrics.Meter`, never a
  metrics library (`metrics_test.go`). The table below lists what it records.
- Figures about the whole database are the control plane leader's, the outbox's backlog among them.
- With `Options.Metrics`, `New` makes the engine's `workMetrics` the jobs store's `Observer`
  (`work_metrics.go`). It records the work that every process commits: runs that ended, their
  steps, their agents' tokens, retries, PR Steward's runs and waits at gates.
- A pipeline's or step's name, a harness, a model and a repository go through a `metrics.Bound`,
  so a label never grows without a limit. Only `jidoka_runs_ended_total` carries the repository.
- A runner's second report of a run counts nothing
  (`TestARunThatFailsAStepAndIsRetriedIsCountedOnceForEachReport`).

| Metric | Who records it | When |
| --- | --- | --- |
| `jidoka_run_claim_seconds` | `Assign` | Once the claim commits, measured from the run's `queued_at` |
| `jidoka_runs_lost_total` | `expireLeases` | For each run that it ends |
| `jidoka_outbox_attempts_total` | `deliverRows` | For each attempt at an outbox row, by its kind and by whether the row was delivered, failed or dropped |

## Tests

- `go test ./internal/engine` is a contract test on SQLite.
- Most tests take a job's steps by calling `Advance`.
- `durable_test.go` and `durable_trigger_test.go` test the workflows themselves, with DBOS, a
  leader and its handover. With `TEST_POSTGRES_URL` set, these tests run on PostgreSQL.
