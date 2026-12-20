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
sequence of events a job can take, breadth first from a new job. It calls the real `jobs.Decide`
at each step, and checks nine properties on every step. Because it calls the code it checks, a
change to `Decide` that breaks a property fails here.

## Properties

- **No illegal transition is accepted.** A job takes an event only in a state that the table in
  the test allows. It moves only to a state that the table allows. An event that it must refuse
  returns an `*IllegalError`, and leaves the job and its effects untouched. Examples are a gate
  approval with no checkpoint, and a rerun while a run is going. Every move reaches a well-formed
  job:
  - Only a waiting job has a live gate.
  - Only a working job resumes, waits for a merge gate run or waits to retry.
  - A job that waits for a usage limit waits to retry.
  - Only a job in review waits to merge.
  - Only a working or waiting job has a reply waiting.
  - No job both resumes and waits for a merge gate run.

  Harm if broken: a job moves where no code path expects it. Examples are a cancelled job that
  starts running, and a waiting job with no gate to approve.
- **A resumed gate keeps its checkpoint.** A run that stops at a gate keeps its own checkpoint.
  Once a person approves the gate, the job resumes from the step after it, from that checkpoint.
  The job keeps both through a runner starting, a reply arriving and each retry after a lost
  runner or a failed run. It keeps them until a run settles the turn. A usage limit can stop a run
  that saved a checkpoint. Then the job moves to the step that hit the limit, from that run's
  checkpoint, which holds the work since the gate. No step on the way drops a checkpoint. Harm if
  broken: an approved job reruns its work from scratch, or a retry restores the wrong workspace.
- **A rerun ends active work.** A rerun happens in three ways:
  - A person runs the job again, or replies to a job with no run going.
  - PR Steward runs the job again.
  - A run that ends while a reply waits runs the job again.

  A rerun leaves nothing of the turn before it live. No merge waits on checks, and no merge gate
  verdict or merge gate run is left. No gate is open. No retry of the turn before, a usage limit's
  included, is counted or waits on its backoff. PR Steward's run waits only on PR Steward's own
  backoff. A person's rerun starts afresh unless it names a step and a checkpoint. `Decide`
  refuses a rerun while a run is going, which the first property checks. Harm if broken: the new
  run's pull request merges on the old run's verdict. Or the new turn gets fewer retries than its
  pipeline allows, or two turns of one job run at once.
- **A reply reaches a run.** A reply to a job whose run is going never stops the run or moves the
  job. The reply waits (`Job.Replied`) for the job's next run. While a reply waits, a run that ends
  leaves the job going on to a run that reads the log. That is a retry or a gate with the reply
  still waiting, or a run from the first step. Only a runner that takes a run that reads the log
  reads the reply, and every run but the merge gate run reads the log. Only the end of the job's
  turn drops the reply. Harm if broken: a person's note sits in the log unread, or a reply cancels
  the work that the person meant it to steer.
- **A held push waits for a person.** If the push guard held a run's push, the run fails its job
  at once. The failure says what the guard held, and the job gets no retry, unless a waiting reply
  runs the job again. Only a person who runs the job again from the step that held the push lets
  the push through (`Job.PushAllowedBy`). That holds only for that run and its retries. Harm if
  broken: a change that a person never saw reaches the forge. Or the job burns its retries on a
  push that the guard holds each time.
- **A run over budget never retries.** A run can go over its budget, or a spent budget can keep it
  from starting. Then the run fails its job at once with the cap it hit (`Job.OverBudget`). It
  counts no retry, whatever the pipeline's retry policy, unless a waiting reply runs the job
  again. Only a failed job keeps what it went over. Harm if broken: a job with nobody watching
  spends its budget again on every retry, so a loop costs more than one budget.
- **A comment acts once, and a bot within its rounds.** Comments move a job's place among them
  (`Job.PRReadThrough`) to the last one read. These are comments on the pull request that the job
  acts on. No other event moves that place. `Decide` refuses comments that the job read before, comments
  from a stale look, and comments on a pull request that the job no longer follows. A review bot
  runs the job again only as often as its retry policy allows, and only from review. The bot cannot
  stop the job. After that, its findings leave the pull request for a person, so nothing waits to
  merge it. Harm if broken: one comment starts a run at every look, or a review bot and an agent
  answer each other forever.
- **A verdict counts once, and only when a person answers it.** A merge gate verdict waits for an
  answer (`Job.MergeGateAt`) only while the job still has it. It never waits on an eval job, or on
  a job that works or waits at a gate. An event adds at most one to `Job.Agreement`, only for a
  verdict that waits, and then the verdict waits no more. The end of a run, PR Steward, a review
  bot and a merge that Jidoka made never add one. Harm if broken: the agreement that a person reads
  before they turn auto-merge on counts Jidoka agreeing with itself.
- **A diagnosis follows only a fix run.** Only PR Steward's requeue for a failed check gives a job
  a check to fix (`Job.FixingCheck`). The job keeps it only while it works or waits at a gate. A
  run's diagnosis moves the job only when the run succeeded in that turn with no reply waiting.
  Then the diagnosis moves the job back to review with no merge gate run. The job watches the pull
  request only with the diagnosis's watch, which runs the check again at the head that the merge
  gate judged. Any other run's diagnosis counts for nothing. Harm if broken: an agent's word that a
  check is flaky sends a pull request that nobody judged back to a watch that can merge it. Or a
  run that nobody sent to fix a check skips its merge gate run.

## Bounds

The search starts from a new job, a new automation's job and a new eval job. It tries 59 events
at every step. These are each way a run can end, each person's action, and each look at the pull
request and its checks, with stale and busy variants. It runs to a fixed point, about 121,000
states and 7,038,000 steps in about thirty-five seconds. Every run spends nothing, so what a job
has spent stays zero, and the states stay few. For the same reason, `decide_test.go` covers a
person who raises the budget, and the search does not.

The search compares states with their times reduced to set or not set. That works because
`Decide` reads the clock only to time out a gate and to measure the wait for a usage limit. Each
of those events picks its own time. The comparison leaves out the agreement counts, because
they only grow and `Decide` never reads them.

The retry policies are small. They allow two retries after a lost runner, one after a failed run,
one for a usage limit, one for PR Steward and one for a review bot. These policies reach every retry path
without a larger state space. The search fails if it never takes a move that the table in the
test allows. It also fails if it never reaches the states that a property constrains. Examples are
a retry of a run that resumes from an approved gate, and a run that ends while a reply waits and
would end the job.

The search does not cover these things:

- the store, as it applies the effects
- events that arrive at once (the store takes the job's row for each, so they never do)
- inputs outside the 59 events, such as other gate timeouts or retry policies
