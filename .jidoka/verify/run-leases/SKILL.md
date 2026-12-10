---
name: run-leases
description: Use when changing how a runner takes a queued run, how a lease is renewed or swept, which runner messages the control plane accepts, or how a job retries after a lost runner.
tool: tlc
command: scripts/tlc.sh .jidoka/verify/run-leases/RunLeases.tla
covers:
  - internal/engine/leases.go
  - internal/engine/advance.go#queueRun
  - internal/engine/engine.go#advance
  - internal/engine/engine.go#Assign
  - internal/engine/engine.go#Heartbeat
  - internal/engine/engine.go#Complete
  - internal/engine/retry.go#defaultRetry
  - internal/controlplane/runner_protocol.go#ownedRun
  - internal/controlplane/runner_protocol.go#heartbeat
  - internal/controlplane/runner_protocol.go#complete
  - internal/jobs/store/run.go#AwaitsRun
  - internal/jobs/store/run.go#QueueRun
  - internal/jobs/store/run.go#ClaimRun
  - internal/jobs/store/run.go#claim
  - internal/jobs/store/run.go#RenewLease
  - internal/jobs/store/run.go#CompleteRun
  - internal/jobs/store/run.go#ExpireLease
  - internal/jobs/store/intake.go#busy
  - internal/jobs/decide.go#transition
  - internal/jobs/decide.go#runEnded
  - internal/jobs/decide.go#failed
  - internal/jobs/decide.go#retryRun
  - internal/jobs/retry.go#retry
  - internal/jobs/retry.go#newTurn
  - internal/runs/runs.go#Decide
  - internal/runs/store/queue.go#Claim
  - internal/runs/store/queue.go#Renew
  - internal/runs/store/queue.go#Expired
  - internal/runs/store/queue.go#Expire
  - internal/runs/store/queue.go#StopForJob
  - internal/runs/store/complete.go#LockRunning
  - internal/runs/store/complete.go#Finish
  - internal/runs/store/jobs.go#ActiveCount
  - internal/runs/store/queries/shared.sql
sync_commit: 83b1fef2c4d162facf1f4d872f61f576988471ee
---

# Run leases

`RunLeases.tla` models one job, the runs its workflow queues, the runners that take and report on
them, the leader's sweep that ends each run whose lease ran out as a lost run, and the person who
cancels the job or gives it a new turn. `RunLeases.cfg` sets the constants. The command runs TLC on
it through `scripts/tlc.sh`, which fails when an invariant breaks or when an action never runs,
so no property holds only because nothing reaches the states it constrains. TLC
explores 140,702 distinct states in about 7 seconds with two workers.

## Properties

- **A lost run is retried at most three times.** Three is the default policy counted in runs:
  `retry.runner_lost` gives two retries (`defaultRetry` in `internal/engine/retry.go`), so a job
  whose runner is lost runs at most three times in all and then fails. The model takes the retries
  as the constant `Retries`, 2 in `RunLeases.cfg`. It counts the runs of the job's current turn
  that a lost runner ended: each run that ended interrupted and that nobody cancelled, whether the
  sweep ended it (`jobstore.ExpireLease`) or its runner stopped it by itself (`runs.Decide` makes a
  run its runner reports cancelled interrupted). `LostRunsWithinRetries` says a turn loses at most
  `Retries + 1` runs. `FailsWhenRetriesRunOut` says the job is failed exactly when it lost
  `Retries + 1`: at the last one, and never before. A person's turn (a rerun, a reply to a job in
  review, a gate approval) and a PR Steward requeue start a new turn, which counts from zero
  (`Job.newTurn`). A run that settles does not: the merge gate run after it, or a failed run's
  retry, counts on from the same number. `LostRunsWithinRetries` follows from
  `FailsWhenRetriesRunOut`, because a failed job queues no run. TLC checks both, and a change that
  breaks the bound breaks `FailsWhenRetriesRunOut` first, at the last lost run. Harm if broken: a
  job whose runners keep dying runs without end and holds runner slots, or it fails before it has
  used its retries.
- **Two runners never hold the same run.** A runner holds a run while the run is running and was
  handed to it (`runs.runner`). `OneRunnerPerRun` says the control plane hands a run to one runner
  at most, ever: a claim takes a run only while it is queued (`ClaimRun`'s `AND status = 'queued'`),
  and no run is queued again. `OnlyTheHolderIsHeard` says it renews a lease or records a completion
  only for the runner that holds the run: `Server.ownedRun` checks the runner, and `LockRunning`
  checks that the run is running. So a runner whose run was ended as lost, because it crashed or
  because it was cut off and kept running, gets cancel for its heartbeats and an error for its
  completion. `SweepEndsOnlyRunOutLeases` says the sweep ends as lost only a run whose lease ran
  out, and that run stays interrupted with its lease run out: a heartbeat that renews the lease
  after the sweep listed the run wins (`ExpireRun`'s `AND lease_expires_at <= now`).
  `OneLiveRunPerJob` says the retry is a new run, queued only once the lost run has ended: at most
  one queued or running run is its job's turn. `ExpireLease` ends the run in the transaction that
  tells its job, and `AwaitsRun` counts running runs too. A run someone cancelled may still run
  beside a later one, but its end never moves the job (`Run.CancelRequested`). Harm if broken: two
  runners work on the job's branch at once, a lost runner's late result lands on its retry's turn,
  or a live runner's run is retried under it.

## Where the model departs from the code

- **One job.** Jobs share no run and no lease, and the claim, a heartbeat, a completion and the
  sweep each lock the row of the run's own job. A second job would only interleave steps that
  cannot affect the first.
- **Time is abstract.** A lease may run out at any step while its run runs (`LeaseRunsOut`),
  whatever the 30-second heartbeat and the 10-minute lease would allow. A retry's backoff and a
  run's wait for a runner are steps like any other. The model covers more orders than real
  timings allow, never fewer.
- **Runners are untrusted and keep no state.** Any runner may take a queued run, and send a
  heartbeat or a completion about any run, at any step. A message the control plane refuses
  changes nothing. So a crash is a runner that sends nothing more, a partition is a runner that
  sends nothing for a while, and coming back late is a message that arrives after the sweep. A
  restarted runner and one that names another runner's run are covered too. Slots, the stream,
  `Exchange`, acks and resends are not modeled: a resent completion is one more message about a
  run that no longer runs.
- **A report carries only its outcome.** It says the run settled (succeeded, failed, timed out or
  waits at a gate) or was cancelled. After a run settles, the job either works on (the merge gate
  run, a failed run's retry, or input that waited) or its turn settles, and the model tries both.
  It does not tell done, in review, waiting at a gate and failed at a step apart: each ends the
  turn and lets a person start the next.
- **A person's turn comes only when no run is queued or running.** `NewTurn` stands for a rerun, a
  reply to a job in review, a gate approval and a PR Steward requeue. A reply to a working job is
  left out: it restarts the count at the run that is going, as `NewTurn` restarts it at the next.
  A cancel comes only while the job works: a cancel in review or at a gate ends a turn with no run,
  as a settled turn does.
- **A project's cap never holds a claim back.** `ClaimRun` passes over a run of a job that holds
  no place while its project's places are taken, and the run stays queued. The model lets every
  claim through, so it covers every order the cap allows, and each property is an invariant, which
  holds on any subset of those orders.
- **The workflow's `AwaitsRun` and `QueueRun` are one step.** They are two transactions, but a job
  has one workflow and nothing else queues its runs, so nothing queues a run between them.
- **The sweep handles its whole listing before it lists again.** A leader that stops halfway
  leaves the rest of its listing for later. A second leader's pass meets the same checks in
  `ExpireLease`.
- **An ended run keeps no lease.** Every read of `runs.lease_expires_at` is of a running run, so the
  model forgets the lease of a run its runner ended. It keeps the lease of a run the sweep ended,
  which `SweepEndsOnlyRunOutLeases` reads.
- **The ownership check reads `runs.runner` inside the transaction.** `Server.ownedRun` reads it
  before. The claim writes it once, so both read the same value.
- **One retry policy for every run.** A reload can change `retry.runner_lost` between runs, and each
  run's end reads the factory it was queued with. The property then holds for the policy each end
  reads.
- **Left out because they never renew a lease or count a lost runner:** a refused run
  (`Engine.refuse` fails the job), a queued run's queue timeout (`jobstore.TimeOutQueue`), step
  output (`IngestEvents`, which `LockRunning` guards as it guards a completion), `RefreshToken`,
  and a database error that makes a runner resend.
- **The job's branch is not modeled.** A runner whose run was ended as lost still holds the forge
  token it was given, and can push with it until the token expires. The control plane refuses its
  reports but cannot stop its pushes.
- **Small constants.** Two runners, so two can race for one run and one can report on the other's.
  `Retries = 2`, the default, so the model checks three runs as the code ships. Four runs: the
  three a turn can lose, and one more for a run that settles first, a person's next turn, or a
  broken retry to lose. Runners are symmetric, which halves the states.

## Done when

- [x] CI runs it: the Formal checks job runs `just verify-mutants`, which runs the command above
  and then each mutant.
- [x] It fails on a deliberately broken model. Each patch in `mutants/` breaks the model as a bug
  in the code would, and `just verify-mutants run-leases` applies it to a copy of the tree and
  expects TLC to report the invariant named in its `Expect:` line:
  - `mutants/retry-does-not-count.patch`: a retry after a lost runner is not counted in
    `Retried[RunnerLost]`. Caught by "a lost run is retried at most three times"
    (`FailsWhenRetriesRunOut`).
  - `mutants/sweep-leaves-the-run-running.patch`: `ExpireLease` tells the job but leaves the run
    running, so the next sweep counts the same lost run again. Caught by "a lost run is retried at
    most three times" (`FailsWhenRetriesRunOut`).
  - `mutants/rerun-keeps-the-count.patch`: a person's turn keeps the count of lost runners, so the
    first lost runner after a rerun fails the job. Caught by "a lost run is retried at most three
    times" (`FailsWhenRetriesRunOut`).
  - `mutants/claim-a-taken-run.patch`: a claim takes a run that is no longer queued. Caught by "two
    runners never hold the same run" (`OneRunnerPerRun`).
  - `mutants/completion-from-another-runner.patch`: a completion is recorded without
    `Server.ownedRun`. Caught by "two runners never hold the same run" (`OnlyTheHolderIsHeard`).
  - `mutants/completion-of-an-ended-run.patch`: a completion is recorded for a run that no longer
    runs. Caught by "two runners never hold the same run" (`OnlyTheHolderIsHeard`).
  - `mutants/heartbeat-into-an-ended-run.patch`: a heartbeat renews a run that no longer runs.
    Caught by "two runners never hold the same run" (`OnlyTheHolderIsHeard`).
  - `mutants/sweep-ends-a-renewed-run.patch`: the sweep ends a run whose runner renewed the lease
    after the listing. Caught by "two runners never hold the same run"
    (`SweepEndsOnlyRunOutLeases`).
  - `mutants/queue-beside-a-running-run.patch`: the workflow queues the next run while the last one
    still runs. Caught by "two runners never hold the same run" (`OneLiveRunPerJob`).
