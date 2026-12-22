# internal/sources

The sources module is the intake: every way that a job starts.

## Owns

- `internal/sources`:
  - `Intake`: the web app, the run API, MCP, linked triggers, forks and evals
  - `Schedule`: automations on cron
  - `Poller` and `TrackerRules`: trackers
  - the Linear tracker.
- GitHub's and Forgejo's issues are trackers of the [forge adapters](../forge/AGENTS.md).
- The module owns no table. Jobs and source cursors live in the
  [jobs store](../jobs/AGENTS.md).

## Invariants

### Starting jobs

- **One way in.** Only this module creates jobs. Every path ends in `Intake.Orchestrator.Start` (the
  [Orchestrator port](../orchestrator/AGENTS.md)). So a new way to start work goes through
  `Intake`, not around it. `Schedule` and `Poller` start, reply to and cancel jobs through
  their `Intake`.
- **Source keys.** Every request has a source key. A repeated key returns the job that it first
  made, so a retry starts nothing new. Held by `intake_test.go`.
- **Whom a job acts for.** Every request names whom its job acts for (`ActsFor`), never only a
  login. This module does not decide whether that person can write. The engine's `Start` and
  `Signal` decide it
  ([ADR 0024](../../docs/adr/0024-the-forge-decides-who-may-have-jidoka-write.md)).

### Evals

- **Check before create.** `Intake.StartEval` makes eval jobs. It checks every job that the call
  asks it to replay before it creates any.
- **One replay per trial.** An eval's source keys (`eval:<hash>:<job>:<trial>`) make a second
  start of the eval start only the trials that it lacks. Held by
  `TestStartEvalReplaysEachJobOncePerTrial`.
- **No weaker placement.** The candidate's pipeline must ask for at least the isolation and every
  `runs_on` label of the current factory's pipeline of that name. So an eval job runs only where
  that pipeline can run. Held by
  `TestStartEvalRefusesACandidateThatWouldRunWhereThePipelineMayNot`.
- **Default replays.** An eval that names no job replays the newest finished jobs of the
  pipelines that the candidate changes (`factory.Touched`). It never replays an eval job, or a job
  with no commit that it started from. Held by
  `TestStartEvalPicksTheNewestFinishedJobsOfThePipelinesTheCandidateChanges`.

### Forked jobs

- **The same start.** `Intake.Fork` starts a job from the commit that the first job started from.
  It refuses a job whose start commit is not known, and an eval job. Held by
  `TestAForkNeedsAKeyAStartCommitAndAJobThatIsNoEval`.
- **Nothing that belongs to the first job.** A forked job gets no issue, no parent and no later
  linked jobs (`TestAForkTriesTheWorkOfTheFirstJobFromTheSameCommit`).

### Automations

- **A saved automation acts for its creator.** An automation saved in the web app acts for the
  user in its `created_by`. `NewSchedule` requires `MayStart`. `Schedule` asks `MayStart` before
  each scheduled start.
- **Pause, not fail.** While that user cannot start jobs, `Schedule` skips the start and reports
  the automation paused. A manual run is the caller's, so it is not paused. Held by
  `TestASavedAutomationPausesWhileItsCreatorCannotStartJobs` in `internal/controlplane`.
- **Budgets.** Each job that an automation starts, scheduled or by hand, carries the automation's
  `budget`. The engine reads its `daily_budget` through the control plane. Held by
  `TestAnAutomationsJobsGetItsBudget`.

### Trackers

- **The port.** A tracker adapter implements the `tracker.Tracker` port in
  [`internal/tracker`](../tracker), which imports nothing from here.
- **The poller only reads.** The poller starts jobs, runs a job again for a reply, and cancels a
  job whose issue left Jidoka or In Progress. It never tells the tracker what happened to a job.
  That message is an outbox row that the jobs store writes with the event, and the
  [engine](../engine/AGENTS.md) sends it.
- **Moves after the start.** The poller watches a job for a move only once the engine delivered its
  start. So the poller never reads a start that the engine still retries as a person who moved the
  issue.
- **One Linear comment per key.** A Linear comment with a key carries an ID derived from the
  key (`commentID`). A repeat of the same comment finds it and counts as sent. Held by
  `linear_test.go` and `tracker_crash_test.go`.
- **The cursor.** `Poller` moves its cursor past a timestamp only once it handled every assignment
  at that timestamp. So a cap, an error or a restart neither misses nor repeats an assignment.
- **Linear, oldest first.** Linear lists issues with the newest update first. The Linear tracker
  reads that list from its end. So a read that stops at its page limit holds the oldest issues,
  as the port asks. It fails when a list that it cut was not in that order. Held by
  `linear_cut_test.go`.
- **Who can start a job.** An assignment starts a job, and a reply runs one again, only when
  `Poller.Senders` (`senders.go`) lets its author. On a forge, the author must be able to write
  to the repository. On Linear, the author must be in `allowed_users`. Held by
  `senders_test.go`.
- **Labels that choose.** A `pipeline:<name>` or `base:<branch>` label counts only when someone who
  may start jobs put it on. A label that does not count starts no job, and Jidoka says why on the
  issue once. A `base:<branch>` label starts a job only when the forge has that branch. If the forge
  does not answer, the poll tries again. Held by `rules_test.go`.
- **Text that can change.** A text that someone could edit after the label went on starts nothing
  unless its author can write too. Whoever put the label on read only the text at that time. Held
  by `senders_test.go`.

## Tests

- `go test ./internal/sources` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set)
- `poller_test.go` tests what the `Poller` does against `fakeTracker`, a tracker held in memory.
  An adapter's tests, such as `linear_test.go`, check only what it sends to its tracker and
  reads back.
