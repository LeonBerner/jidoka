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
  - internal/engine/credentials.go#Heartbeat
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

`RunLeases.tla` models one job and the runs that its workflow queues. It also models the runners
that take and report on them, the leader's sweep, and the person who cancels the job or gives it
a new turn. The sweep ends each run whose lease ran out as a lost run. `RunLeases.cfg` sets the
constants. The command runs TLC on it through `scripts/tlc.sh`. The script fails when an
invariant breaks or when an action never runs. So no property holds only because nothing reaches
the states it constrains. TLC explores 140,702 distinct states in about 7 seconds with two
workers.

## Properties

- **A lost run is retried at most three times.** Three is the default policy, counted in runs.
  `retry.runner_lost` gives two retries (`defaultRetry` in `internal/engine/retry.go`). So a job
  whose runner is lost runs at most three times in all, and then fails. The model takes the
  retries as the constant `Retries`, 2 in `RunLeases.cfg`. It counts the runs of the job's current
  turn that a lost runner ended. These are the runs that ended interrupted and that nobody
  cancelled. The sweep can end such a run (`jobstore.ExpireLease`), or its runner can stop it by
  itself (`runs.Decide` makes a run interrupted when its runner reports it cancelled).
  `LostRunsWithinRetries` says a turn loses at most `Retries + 1` runs. `FailsWhenRetriesRunOut`
  says the job is failed exactly when it lost `Retries + 1`: at the last one, and never before.
  These start a new turn, which counts from zero (`Job.newTurn`): a person's turn (a rerun, a
  reply to a job in review, a gate approval) and a PR Steward requeue. A run that settles does
  not start a new turn. The merge gate run after it, or a failed run's retry, counts on from the
  same number. `LostRunsWithinRetries` follows from `FailsWhenRetriesRunOut`, because a failed job
  queues no run. TLC checks both. A change that breaks the bound breaks `FailsWhenRetriesRunOut`
  first, at the last lost run. Harm if broken: a job whose runners keep dying runs without end and
  holds runner slots. Or it fails before it has used its retries.
- **Two runners never hold the same run.** A runner holds a run while the run is running and was
  handed to it (`runs.runner`). `OneRunnerPerRun` says the control plane hands a run to one runner
  at most, ever. A claim takes a run only while it is queued (`ClaimRun`'s `AND status = 'queued'`),
  and no run is queued again. `OnlyTheHolderIsHeard` says the control plane renews a lease or
  records a completion only for the runner that holds the run. `Server.ownedRun` checks the
  runner, and `LockRunning` checks that the run is running. A runner's run can end as lost because
  the runner crashed, or because it was cut off and kept running. Either way, that runner gets
  cancel for its heartbeats and an error for its completion. `SweepEndsOnlyRunOutLeases` says the
  sweep ends as lost only a run whose lease ran out. That run stays interrupted with its lease run
  out. A heartbeat that renews the lease after the sweep listed the run wins (`ExpireRun`'s
  `AND lease_expires_at <= now`). `OneLiveRunPerJob` says the retry is a new run, queued only once
  the lost run has ended. At most one queued or running run is its job's turn. `ExpireLease` ends
  the run in the transaction that tells its job, and `AwaitsRun` counts running runs too. A run
  that someone cancelled can still run beside a later one, but its end never moves the job
  (`Run.CancelRequested`). Harm if broken: two runners work on the job's branch at once. Or a lost
  runner's late result lands on its retry's turn, or a live runner's run is retried under it.

## Where the model departs from the code

- **One job.** Jobs share no run and no lease. The claim, a heartbeat, a completion and the sweep
  each lock the row of the run's own job. A second job would only interleave steps that cannot
  affect the first.
- **Time is abstract.** A lease can run out at any step while its run runs (`LeaseRunsOut`),
  whatever the 30-second heartbeat and the 10-minute lease would allow. A retry's backoff and a
  run's wait for a runner are steps like any other. The model covers more orders than real
  timings allow, never fewer.
- **Runners are untrusted and keep no state.** Any runner can take a queued run at any step. Any
  runner can also send a heartbeat or a completion about any run, at any step. A message that the
  control plane refuses changes nothing. These cases follow:
  - A crash is a runner that sends nothing more.
  - A partition is a runner that sends nothing for a while.
  - A late return is a message that arrives after the sweep.

  The model also covers a restarted runner, and a runner that names another runner's run. It does
  not model slots, the stream, `Exchange`, acks and resends. A resent completion is one more
  message about a run that no longer runs.
- **A report carries only its outcome.** It says the run settled (succeeded, failed, timed out or
  waits at a gate) or was cancelled. After a run settles, the job either works on (the merge gate
  run, a failed run's retry, or input that waited) or its turn settles. The model tries both. It
  does not tell done, in review, waiting at a gate and failed at a step apart. Each of them ends
  the turn and lets a person start the next.
- **A person's turn comes only when no run is queued or running.** `NewTurn` stands for four
  actions. They are a rerun, a reply to a job in review, a gate approval and a PR Steward requeue.
  The model leaves out a reply to a working job. That reply restarts the count at the run that is
  going, as `NewTurn` restarts it at the next. A cancel comes only while the job works. A cancel
  in review or at a gate ends a turn with no run, as a settled turn does.
- **A project's cap never holds a claim back.** `ClaimRun` passes over a run of a job that holds
  no place while its project's places are taken. The run stays queued. The model lets every
  claim through, so it covers every order that the cap allows. Each property is an invariant, and
  an invariant holds on any subset of those orders.
- **The workflow's `AwaitsRun` and `QueueRun` are one step.** They are two transactions. But a job
  has one workflow and nothing else queues its runs, so nothing queues a run between them.
- **The sweep handles its whole listing before it lists again.** A leader that stops halfway
  leaves the rest of its listing for later. A second leader's pass meets the same checks in
  `ExpireLease`.
- **An ended run keeps no lease.** Every read of `runs.lease_expires_at` is of a running run. So
  the model forgets the lease of a run that its runner ended. It keeps the lease of a run that the
  sweep ended, which `SweepEndsOnlyRunOutLeases` reads.
- **The ownership check reads `runs.runner` inside the transaction.** `Server.ownedRun` reads it
  before. The claim writes it once, so both read the same value.
- **One retry policy for every run.** A reload can change `retry.runner_lost` between runs, and each
  run's end reads the factory that it was queued with. The property then holds for the policy that
  each end reads.
- **Left out because they never renew a lease or count a lost runner:**
  - a refused run (`Engine.refuse` fails the job)
  - a queued run's queue timeout (`jobstore.TimeOutQueue`)
  - step output (`IngestEvents`, which `LockRunning` guards as it guards a completion)
  - `RefreshToken`
  - a database error that makes a runner resend
- **The job's branch is not modeled.** A runner whose run ended as lost still holds the forge token
  that it was given. It can push with that token until the token expires. The control plane
  refuses its reports but cannot stop its pushes.
- **Small constants.** Two runners, so two can race for one run and one can report on the other's.
  `Retries = 2`, the default, so the model checks three runs as the code ships. Four runs: the
  three that a turn can lose, and one more. The extra run is for a run that settles first, a
  person's next turn, or a broken retry to lose. Runners are symmetric, which halves the states.
