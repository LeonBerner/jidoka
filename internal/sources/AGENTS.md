# internal/sources

The intake: every way a job starts.

## Owns

- `internal/sources`: `Intake` (the web app, the run API, MCP, linked triggers and evals), `Schedule`
  (automations on cron), `Poller` and `TrackerRules` (trackers), and the Linear tracker. GitHub's
  and Forgejo's issues are trackers of the [forge adapters](../forge/AGENTS.md). It owns no
  table: jobs and source cursors live in the [jobs store](../jobs/AGENTS.md).

## Invariants

- Only this module creates jobs. Every path ends in `Intake.Orchestrator.Start` (the
  [Orchestrator port](../orchestrator/AGENTS.md)), so a new way to start work goes through
  `Intake`, not around it. `Schedule` and `Poller` start, reply to and cancel jobs through their
  `Intake`.
- `Intake.StartEval` makes eval jobs: it checks every job it is asked to replay before it creates
  any, and an eval's source keys (`eval:<hash>:<job>:<trial>`) make starting it again start only
  the trials it lacks (`TestStartEvalReplaysEachJobOncePerTrial`). The candidate's pipeline asks
  for at least the isolation and every `runs_on` label of the current factory's pipeline of that
  name, so an eval job runs only where that pipeline may
  (`TestStartEvalRefusesACandidateThatWouldRunWhereThePipelineMayNot`). An eval that names no job
  replays the newest finished jobs of the pipelines the candidate changes (`factory.Touched`),
  never an eval job or a job with no commit it started from
  (`TestStartEvalPicksTheNewestFinishedJobsOfThePipelinesTheCandidateChanges`).
- Every request has a source key, and a repeated key returns the job it first made, so a
  retry starts nothing new. `intake_test.go` checks it.
- An automation saved in the web app acts for the user in its `created_by`. `Schedule` asks
  `MayStart`, which `NewSchedule` requires, before each scheduled start, and skips the start and
  reports the automation paused while that user may not start jobs. A manual run is the
  caller's, so it is not paused (`TestASavedAutomationPausesWhileItsCreatorCannotStartJobs` in
  `internal/controlplane`).
- Each job an automation starts, scheduled or by hand, carries the automation's `budget`; its
  `daily_budget` the engine reads through the control plane (`TestAnAutomationsJobsGetItsBudget`).
- A tracker adapter implements the `tracker.Tracker` port in [`internal/tracker`](../tracker),
  which imports nothing from here.
- The poller only reads: it starts jobs, runs a job again for a reply, and cancels a job whose
  issue left Jidoka or In Progress. It never tells the tracker what happened to a job. That is an
  outbox row the jobs store writes with the event, and the [engine](../engine/AGENTS.md) sends
  it. A job is watched for a move only once its start was delivered, so a start that is still
  being retried is never read as a person moving the issue.
- A Linear comment with a key carries an ID derived from it (`commentID`), so a repeat of the same
  comment finds it and counts as sent. `linear_test.go` and `tracker_crash_test.go` check it.
- `Poller` moves its cursor past a timestamp only once every assignment at it is handled, so a
  cap, an error or a restart neither misses nor repeats one. An assignment starts a job, and a reply
  runs one again, only when `Poller.Senders` (`senders.go`) lets its author: on a forge, who may
  write to the repository, and on Linear, who is in `allowed_users`. A text that may have changed
  after the label went on starts nothing unless its author may write too (`senders_test.go`).
- Every request names whom its job acts for (`ActsFor`), never only a login. This module does not
  decide whether they may write: the engine's `Start` and `Signal` do
  ([ADR 0024](../../docs/adr/0024-the-forge-decides-who-may-have-jidoka-write.md)).

## Tests

- `go test ./internal/sources` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
- `poller_test.go` tests what the `Poller` does against `fakeTracker`, a tracker held in memory.
  An adapter's tests, such as `linear_test.go`, check only what it sends to its tracker and
  reads back.
