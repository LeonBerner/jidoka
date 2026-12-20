---
name: jobs-decide
description: Use when changing how a job moves between states, in jobs.Decide or the job, event, effect and retry types it reads.
tool: go
command: just verify-jobs-decide
covers:
  - internal/jobs/decide.go
  - internal/jobs/agreement.go
  - internal/jobs/job.go
  - internal/jobs/events.go
  - internal/jobs/effects.go
  - internal/jobs/retry.go
  - internal/jobs/usage_limit.go
sync_commit: 6e14c5cbb000ced8a8b2528af6a4cf7f2324d3b7
---

# jobs.Decide

`TestDecideHoldsOnEveryBoundedSequence` in `internal/jobs/search_test.go` searches every
sequence of events a job can take, breadth first from a new job, and calls the real
`jobs.Decide` at each step. It checks nine properties on every step. Because it calls the code
it checks, a change to `Decide` that breaks a property fails here.

## Properties

- **No illegal transition is accepted.** A job takes an event only in a state the table in the
  test allows, and moves only to a state it allows. An event it must refuse, such as a gate
  approval with no checkpoint or a rerun while a run is going, returns an `*IllegalError` and
  leaves the job and its effects untouched. Every move reaches a well-formed job: only a waiting
  job has a live gate, only a working job resumes, waits for a merge gate run or waits to retry,
  a job that waits for a usage limit waits to retry, only a job in review waits to merge, only a
  working or waiting job has a reply waiting, and no job both resumes and waits for a merge gate
  run. Harm if broken: a job moves where no code path
  expects it, such as a cancelled job that starts running, or a waiting job with no gate to
  approve.
- **A resumed gate keeps its checkpoint.** A run that stops at a gate keeps its own checkpoint.
  Once a person approves the gate, the job resumes from the step after it, from that checkpoint,
  and keeps both through a runner starting, a reply arriving and each retry after a lost runner or
  a failed run, until a run settles the turn. A usage limit that stops a run which saved a
  checkpoint moves the job to the step that hit it, from that run's checkpoint, which holds the
  work since the gate. No step on the way drops a checkpoint. Harm if broken: an approved job
  reruns its work from scratch, or a retry restores the wrong workspace.
- **A rerun ends active work.** A rerun, whether a person runs the job again or replies to a job
  with no run going, PR Steward runs it again, or a run that ends while a reply waits runs it
  again, leaves nothing of the turn before it live: no merge waits on checks, no merge gate
  verdict or merge gate run is left, no gate is open, and no retry of the turn before, a usage
  limit's included, is counted or waits on its backoff. PR Steward's run waits only on PR Steward's own backoff. A person's
  rerun starts afresh unless it names a step and a checkpoint. A rerun is refused while a run is
  going, which the first property checks. Harm if broken: the new run's pull request merges on
  the old run's verdict, the new turn gets fewer retries than its pipeline allows, or two turns
  of one job run at once.
- **A reply reaches a run.** A reply to a job whose run is going never stops the run or moves the
  job, and waits (`Job.Replied`) for the job's next run. While one waits, a run that ends leaves
  the job going on to a run that reads the log: a retry or a gate with the reply still waiting,
  or a run from the first step. Only a runner taking a run that reads the log, any but the merge
  gate run, reads the reply, and only the job's turn ending drops it. Harm if broken: a person's
  note sits in the log unread, or a reply cancels the work it was meant to steer.
- **A held push waits for a person.** A run whose push the push guard held fails its job at once,
  with what was held and no retry, unless a waiting reply runs the job again. Only a person running
  the job again from the step that held it lets the push through (`Job.PushAllowedBy`), and only for
  that run and its retries. Harm if broken: a change a person never saw reaches the forge, or the
  job burns its retries on a push that is held each time.
- **A run over budget never retries.** A run that went over its budget, or that a spent budget
  kept from starting, fails its job at once with the cap it hit (`Job.OverBudget`) and counts no
  retry, whatever the pipeline's retry policy, unless a waiting reply runs the job again. Only a
  failed job keeps what it went over. Harm if broken: a job with nobody watching spends its
  budget again on every retry, so a loop costs more than one budget.
- **A comment acts once, and a bot within its rounds.** Comments on the pull request that a job acts
  on move its place among them (`Job.PRReadThrough`) to the last one read, and no other event moves
  it. Comments read before, from a stale look, or on a pull request the job no longer follows are
  refused. A review bot runs the job again only as often as its retry policy allows, only from
  review, and may not stop it. After that its findings leave the pull request for a person, so
  nothing waits to merge it. Harm if broken: one comment starts a run at every look, or a review
  bot and an agent answer each other forever.
- **A verdict counts once, and only when a person answers it.** A merge gate verdict waits for an
  answer (`Job.MergeGateAt`) only while the job still has it, and never on an eval job or one that
  works or waits at a gate. An event adds at most one to `Job.Agreement`, only for a verdict that
  waits, and then it waits no more. The end of a run, PR Steward, a review bot and a merge Jidoka
  made never add one. Harm if broken: the agreement a person reads before turning auto-merge on
  counts Jidoka agreeing with itself.
- **A diagnosis follows only a fix run.** Only PR Steward's requeue for a failed check gives a job
  a check to fix (`Job.FixingCheck`), and the job keeps it only while it works or waits at a gate.
  A run's diagnosis moves the job only when the run succeeded in that turn with no reply waiting:
  back to review with no merge gate run, watching the pull request only with the diagnosis's watch,
  which runs the check again at the head the merge gate judged. Any other run's diagnosis counts for
  nothing. Harm if broken: an agent's word that a check is flaky sends a pull request nobody judged
  back to a watch that may merge it, or a run nobody sent to fix a check skips its merge gate run.

## Bounds

The search starts from a new job, an automation's and an eval job, and tries 59 events at every
step: each way a run can end, each person's action, and each look at the pull request and its
checks, with stale and busy variants. It runs to a fixed point, about 121,000 states and 7,038,000
steps in about thirty-five seconds. Every run spends nothing, so what a job has spent stays zero and the
states stay few; a person raising the budget is left to `decide_test.go` for the same reason.
States are compared with their times reduced to set or not set, because `Decide` reads the clock
only to time out a gate and to measure the wait for a usage limit, and each of those events picks
its own time.
The agreement counts are left out of the comparison: they only grow, and `Decide` never reads them.
The retry policies are small (two retries after a lost runner, one after a failed run, one for a
usage limit, one for PR Steward, one for a review bot), which reaches every retry path without a larger state space. The search fails if it
never takes a move the table in the test allows, or never reaches the states a property
constrains, such as a retry of a run that resumes from an approved gate, or a run that ends
while a reply waits and would end the job.

What the search does not cover: the store applying the effects, events that arrive at once (the
store takes the job's row for each, so they never do), and inputs outside the 59 events, such as
other gate timeouts or retry policies.
