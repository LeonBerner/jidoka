---
name: jobs-decide
description: Use when changing how a job moves between states, in jobs.Decide or the job, event, effect and retry types it reads.
tool: go
command: just verify-jobs-decide
covers:
  - internal/jobs/decide.go
  - internal/jobs/job.go
  - internal/jobs/events.go
  - internal/jobs/effects.go
  - internal/jobs/retry.go
sync_commit: af3fad8582740c5f1213a5fa01d4f3f1a4bfbc3c
---

# jobs.Decide

`TestDecideHoldsOnEveryBoundedSequence` in `internal/jobs/search_test.go` searches every
sequence of events a job can take, breadth first from a new job, and calls the real
`jobs.Decide` at each step. It checks three properties on every step. Because it calls the code
it checks, it cannot drift from it: a change to `Decide` that breaks a property fails here.

## Properties

- **No illegal transition is accepted.** A job takes an event only in a state the table in the
  test allows, and moves only to a state it allows. An event it must refuse, such as a gate
  approval with no checkpoint or a rerun while a run is going, returns an `*IllegalError` and
  leaves the job and its effects untouched. Every move reaches a well-formed job: only a waiting
  job has a live gate, only a working job resumes, waits for a merge gate run or waits to retry,
  only a job in review waits to merge, and no job both resumes and waits for a merge gate run.
  Harm if broken: a job moves where no code path expects it, such as a cancelled job that
  starts running, or a waiting job with no gate to approve.
- **A resumed gate keeps its checkpoint.** A run that stops at a gate keeps its own checkpoint.
  Once a person approves the gate, the job resumes from the step after it, from that checkpoint,
  and keeps both through a runner starting, input arriving and each retry after a lost runner or
  a failed run, until a run settles the turn. No step on the way drops a checkpoint. Harm if
  broken: an approved job reruns its work from scratch, or a retry restores the wrong workspace.
- **A rerun ends active work.** A rerun, whether a person runs the job again, replies to a job in
  review or PR Steward runs it again, leaves nothing of the turn before it live: no merge waits
  on checks, no merge gate verdict or merge gate run is left, no gate is open, and no retry of the
  turn before is counted or waits on its backoff. PR Steward's run waits only on PR Steward's own
  backoff. A person's rerun starts afresh unless it names a step and a checkpoint. A rerun is
  refused while a run is going, which the first property checks. Harm if broken: the new run's
  pull request merges on the old run's verdict, the new turn gets fewer retries than its pipeline
  allows, or two turns of one job run at once.

## Bounds

The search starts from a new job, an automation's and an eval job, and tries 40 events at every
step: each way a run can end, each person's action, and each look at the pull request and its
checks, with stale and busy variants. It runs to a fixed point, about 6,000 states and 233,000
steps in under half a second. States are compared with their times reduced to set or not set,
because `Decide` reads the clock only to time out a gate, and the gate's event picks its own time.
The retry policies are small (two retries after a lost runner, one after a failed run, one for PR
Steward), which reaches every retry path without a larger state space. The search fails if it
never takes a move the table in the test allows, or never reaches the states a property
constrains, such as a retry of a run that resumes from an approved gate.

What the search does not cover: the store applying the effects, events that arrive at once (the
store takes the job's row for each, so they never do), and inputs outside the 40 events, such as
other gate timeouts or retry policies.

## Done when

- [x] CI runs it: `go test ./...` runs the test, and the Formal checks job runs
  `just verify-mutants`, which runs `just verify-jobs-decide` and then each mutant.
- [x] It fails on a deliberately broken `Decide`. Each patch in `mutants/` breaks one property, and
  `just verify-mutants jobs-decide` applies it to a copy of the tree and expects the check to fail
  with that property's name:
  - `mutants/cancel-an-ended-job.patch`: a job that has ended takes a cancel. Caught by "no illegal
    transition is accepted: a failed job took "cancel"".
  - `mutants/retry-forgets-the-checkpoint.patch`: a retry after a lost runner starts afresh instead
    of resuming. Caught by "a resumed gate keeps its checkpoint".
  - `mutants/rerun-keeps-the-merge-gate-verdict.patch`: running a job again keeps the merge gate's
    verdict on the pull request. Caught by "a rerun ends active work".
