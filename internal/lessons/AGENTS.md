# internal/lessons

Lessons from corrections: what people keep correcting on merged jobs. This module keeps each
lesson with every piece of its evidence until a lessons pass proposes it to the factory. The pass
proposes it in a pull request that a person reviews.

## Owns

- `internal/lessons`: the evidence, the lesson and its states (`candidate`, `proposed`,
  `merged`, `rejected`, `expired`), and two pure functions. `Corrections` turns one merged job's
  comments, commits, replies and runs into the evidence that counts. `Plan` takes a pass's input
  and the lessons-group agent's groups and decides every lesson's state, what the pass proposes
  and where each change goes. `Settle` moves a proposed lesson on once its pull request merged
  or closed. `Title`, `Body` and `Brief` write a pass's pull request and what the lessons-write
  agent reads.
- `internal/lessons/store`: the `lessons`, `lesson_evidence` and `lesson_reads` tables. It
  records what `Plan` decides and decides nothing.

## Invariants

- `internal/lessons` does no I/O. It imports only the forge's neutral types and the runner
  protocol's secret masking (`internal/archtest`). The store imports only the database and
  `internal/lessons`.
- A comment or reply counts only when a commit or a run followed it before the merge. A person's
  own commit counts as it is. Bots, Jidoka's own account and people who cannot start jobs count
  for nothing (`TestOnlyPeopleWhoMayStartJobsCount`). `Corrections` masks and caps every quote.
- An evidence ID is a hash of the job, the kind and the source (a comment's link, a commit's
  SHA). So a second read of a job adds nothing, and evidence that a lesson holds stays in it
  (`TestEvidenceReadTwiceCountsOnceAndStaysInItsLesson`). The store marks a job read with its
  evidence in one transaction, by the time it merged. So a crash rereads it, and a job that merges
  again is read again.
- `Plan` believes a group only as far as the input bears it out. It drops unknown IDs, it gives
  evidence to one lesson, and it never moves a lesson's evidence to another. Statements are one
  line of at most 300 characters (`TestPlanBelievesAGroupOnlyAsFarAsTheInputBearsItOut`).
- `Plan` proposes a lesson that has `Threshold` distinct jobs (3) and at least one person's
  correction. It does so only when the factory does not state it, and once `MinMergedJobs` jobs
  merged.
  It proposes at most `PerPass` (5) a pass, most jobs first. A rejected lesson waits until its
  jobs double. A candidate with no evidence for `QuietDays` (90) expires.
- A lesson's scope is the one repository that its evidence comes from. When the evidence comes
  from two or more, the lesson is shared. A shared lesson's change goes under `factory/`. A
  project's lesson goes under its overlay, `factory/projects/<repo>/`
  (`TestALessonFromOneProjectIsThatProjectsAndFromTwoIsShared`).
- `Body` puts every quote in a fenced block longer than any run of backticks in it. It escapes
  the statements, which are the one text an agent wrote. So a comment that carries instructions
  shows only as quoted evidence (`TestACommentCarryingInstructionsIsOnlyQuotedEvidence`).
- The same input and groups always make the same plan, and a new lesson's ID comes from its
  evidence. So the control plane can plan a pass's report again and get what the pass proposed.

## Tests

- `go test ./internal/lessons` (unit).
- `go test ./internal/lessons/store` (contract, on SQLite, or on PostgreSQL when
  `TEST_POSTGRES_URL` is set).
