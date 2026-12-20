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
- `Intake.StartEval` makes eval jobs. It checks every job that the call asks it to replay before
  it creates any. An eval's source keys (`eval:<hash>:<job>:<trial>`) make a second start of the
  eval start only the trials it lacks (`TestStartEvalReplaysEachJobOncePerTrial`). The
  candidate's pipeline must ask for at least the isolation and every `runs_on` label of the
  current factory's pipeline of that name. So an eval job runs only where that pipeline can run
  (`TestStartEvalRefusesACandidateThatWouldRunWhereThePipelineMayNot`). An eval that names no job
  replays the newest finished jobs of the pipelines that the candidate changes
  (`factory.Touched`). It never replays an eval job or a job with no commit it started from
  (`TestStartEvalPicksTheNewestFinishedJobsOfThePipelinesTheCandidateChanges`).
- Every request has a source key, and a repeated key returns the job it first made, so a
  retry starts nothing new. `intake_test.go` checks it.
- An automation saved in the web app acts for the user in its `created_by`. `Schedule` asks
  `MayStart`, which `NewSchedule` requires, before each scheduled start, and skips the start and
  reports the automation paused while that user may not start jobs. A manual run is the
  caller's, so it is not paused (`TestASavedAutomationPausesWhileItsCreatorCannotStartJobs` in
  `internal/controlplane`).
- Each job an automation starts, scheduled or by hand, carries the automation's `budget`. The
  engine reads its `daily_budget` through the control plane (`TestAnAutomationsJobsGetItsBudget`).
- A tracker adapter implements the `tracker.Tracker` port in [`internal/tracker`](../tracker),
  which imports nothing from here.
- The poller only reads: it starts jobs, runs a job again for a reply, and cancels a job whose
  issue left Jidoka or In Progress. It never tells the tracker what happened to a job. That is an
  outbox row the jobs store writes with the event, and the [engine](../engine/AGENTS.md) sends
  it. The poller watches a job for a move only once the engine delivered its start. So the poller
  never reads a start that the engine still retries as a person who moved the issue.
- A Linear comment with a key carries an ID derived from it (`commentID`), so a repeat of the same
  comment finds it and counts as sent. `linear_test.go` and `tracker_crash_test.go` check it.
- `Poller` moves its cursor past a timestamp only once every assignment at it is handled, so a
  cap, an error or a restart neither misses nor repeats one. An assignment starts a job, and a reply
  runs one again, only when `Poller.Senders` (`senders.go`) lets its author. On a forge, the
  author must be able to write to the repository. On Linear, the author must be in
  `allowed_users`. A text that can have changed after the label went on starts nothing unless its
  author can write too (`senders_test.go`).
- Every request names whom its job acts for (`ActsFor`), never only a login. This module does not
  decide whether they may write: the engine's `Start` and `Signal` do
  ([ADR 0024](../../docs/adr/0024-the-forge-decides-who-may-have-jidoka-write.md)).

## Tests

- `go test ./internal/sources` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set)
- `poller_test.go` tests what the `Poller` does against `fakeTracker`, a tracker held in memory.
  An adapter's tests, such as `linear_test.go`, check only what it sends to its tracker and
  reads back.
