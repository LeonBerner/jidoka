# internal/lessons

The lessons module keeps lessons from corrections: what people keep correcting on merged jobs. It
keeps each lesson with every piece of its evidence until a lessons pass proposes it to the
factory. The pass proposes it in a pull request that a person reviews.

## Owns

- `internal/lessons`: the evidence, the lesson and its states (`candidate`, `proposed`,
  `merged`, `rejected`, `expired`), and these functions:

| Function | What it does |
| --- | --- |
| `Corrections` | Turns one merged job's comments, commits, replies and runs into the evidence that counts. It is pure. |
| `Plan` | Takes a pass's input and the lessons-group agent's groups. It decides every lesson's state, what the pass proposes and where each change goes. It is pure. |
| `Settle` | Moves a proposed lesson on once its pull request merged or closed. |
| `Title`, `Body`, `Brief` | Write a pass's pull request and what the lessons-write agent reads. |

- `internal/lessons/store`: the `lessons`, `lesson_evidence` and `lesson_reads` tables. The store
  records what `Plan` decides, and decides nothing.

## Invariants

### Imports

- **No I/O.** `internal/lessons` does no I/O, so its rules test as pure functions. It imports
  only the forge's neutral types and the runner protocol's secret masking. The store imports only
  the database and `internal/lessons`. Held by `internal/archtest`.

### Evidence

- **What counts.** A comment or a reply counts only when a commit or a run followed it before the
  merge. A person's own commit counts as it is. Held by `TestOnlyPeopleWhoMayStartJobsCount`.
- **Who counts.** Bots, Jidoka's own account and people who cannot start jobs count for nothing,
  so nobody outside the team can teach the factory. Held by
  `TestOnlyPeopleWhoMayStartJobsCount`.
- **Quotes.** `Corrections` masks and caps every quote, so no secret or long text reaches a
  pull request.
- **Stable IDs.** An evidence ID is a hash of the job, the kind and the source (a comment's link, a
  commit's SHA). This means that a second read of a job adds nothing, and evidence that a lesson
  holds stays in it. Held by `TestEvidenceReadTwiceCountsOnceAndStaysInItsLesson`.
- **Read marks.** The store marks a job read with its evidence in one transaction, by the time that
  the job merged. As a result, a crash rereads the job, and a job that merges again is read again.

### Plans

- **Trust the input, not the agent.** `Plan` believes a group only as far as the input bears it
  out. It drops unknown IDs and gives each piece of evidence to one lesson. It never moves a
  lesson's evidence to another lesson. Held by
  `TestPlanBelievesAGroupOnlyAsFarAsTheInputBearsItOut`.
- **Statements.** A statement is one line of at most 300 characters. Held by
  `TestPlanBelievesAGroupOnlyAsFarAsTheInputBearsItOut`.
- **Same input, same plan.** The same input and groups always make the same plan, and a new lesson's
  ID comes from its evidence. This lets the control plane plan a pass's report again and get what
  the pass proposed.

Thresholds for a proposal:

| Rule | Value |
| --- | --- |
| Distinct jobs that a lesson needs | `Threshold` (3), with at least one person's correction |
| Merged jobs before any proposal | `MinMergedJobs` |
| Lessons a pass proposes | at most `PerPass` (5), most jobs first |
| A rejected lesson | waits until its jobs double |
| A candidate with no evidence for `QuietDays` (90) | expires |

`Plan` proposes a lesson only when the factory does not already state it.

### Scope and output

- **Scope.** A lesson's scope is the one repository that its evidence comes from. When the
  evidence comes from two or more, the lesson is shared. A shared lesson's change goes under
  `factory/`. A project's lesson goes under its overlay, `factory/projects/<repo>/`. Held by
  `TestALessonFromOneProjectIsThatProjectsAndFromTwoIsShared`.
- **Quoted evidence only.** `Body` puts every quote in a fenced block longer than any run of
  backticks in it. It escapes the statements, which are the one text that an agent wrote. As a
  result, a comment that carries instructions shows only as quoted evidence. Held by
  `TestACommentCarryingInstructionsIsOnlyQuotedEvidence`.

## Tests

- `go test ./internal/lessons` (unit).
- `go test ./internal/lessons/store` (contract, on SQLite, or on PostgreSQL when
  `TEST_POSTGRES_URL` is set).
