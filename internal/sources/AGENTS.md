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
  the trials it lacks (`TestStartEvalReplaysEachJobOncePerTrial`). It makes 1 to 5 trials of each
  job, and at most 100 eval jobs in all. The candidate's pipeline asks for at least the isolation and every
  `runs_on` label of the current factory's pipeline of that name, so an eval job runs only where
  that pipeline may (`TestStartEvalRefusesACandidateThatWouldRunWhereThePipelineMayNot`). An eval
  that names no job replays the newest jobs of the pipelines the candidate changes
  (`factory.Touched`) that are done, have a pull request ready or failed, 20 unless it asks for 1
  to 100, and leaves out eval jobs and jobs with no commit they started from. It fails with
  `ErrNothingToReplay` when it finds none
  (`TestStartEvalPicksTheNewestFinishedJobsOfThePipelinesTheCandidateChanges`). No eval job's
  pull request stays open. The [engine](../engine/AGENTS.md) closes it and deletes its branch
  once the job ends.
- Every request has a source key, and a repeated key returns the job it first made, so a
  retry starts nothing new. `intake_test.go` checks it.
- An automation saved in the web app acts for the user in its `created_by`. `Schedule` asks
  `MayStart`, which `NewSchedule` requires, before each scheduled start, and skips the start and
  reports the automation paused while that user may not start jobs. A manual run is the
  caller's, so it is not paused (`TestASavedAutomationPausesWhileItsCreatorCannotStartJobs` in
  `internal/controlplane`).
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
  cap, an error or a restart neither misses nor repeats one. An assignment starts a job only
  when its actor's user ID is in `allowed_users`.
- This module does not import `internal/controlplane` or the runner side
  (`internal/archtest/imports_test.go`).

## Tests

- `go test ./internal/sources` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
- `poller_test.go` tests what the `Poller` does against `fakeTracker`, a tracker held in memory.
  An adapter's tests, such as `linear_test.go`, check only what it sends to its tracker and
  reads back.
