# internal/factory

Loads a team's pipelines, agents, prompts, scripts, skills, project overlays and automations, and
stores what the web app adds to them.

## Owns

- `internal/factory`: `Load` and `FromSources`, which read and validate a `factory/` directory,
  and `Upgrade`, which installs what `Shipped` holds against the manifest: the starter factory
  from `examples/factory` and each skill's folder from `skills/`.
- `prices.yaml` (`prices.go`), the price table `jidoka agent` prices an agent's tokens by when
  its harness reports no cost. It is a source, so a run's snapshot holds it, and not a file a
  step reads: a run carries it as `RunRequest.Prices`.
- `ReadSources`, which reads a factory directory's files without parsing them, so the control
  plane can show edits that do not load yet, and `Touched` in `touched.go`, which names the
  pipelines a candidate factory's changes touch and so the ones an eval replays.
- `CheckSkills` and `ParseSkill` in `skills.go`, the one check of a skill. `internal/archtest`
  runs it on the repository's `skills/`.
- The tables `automations`, `projects` and `factory_snapshots`. A project added in the web app
  keeps its cap, `max_running_jobs`, its home repository, `home`, whether it auto-merges,
  `auto_merge`, and its `daily_budget` in its row (`SetProjectCap`, `SetProjectHome`,
  `SetProjectAutoMerge`, `SetProjectDailyBudget`); `config.yaml` holds all four for the projects
  it lists. A saved automation keeps its `budget` and `daily_budget` as JSON, and a stored budget
  that caps nothing is refused (`TestSavedBudgetsAreKept`).

## Invariants

- No other module reads or writes these tables. The factory asks which snapshots are in use only
  through its one `SnapshotUser`, the jobs store, which answers for queued and running runs and
  for eval jobs ([`internal/archtest`](../archtest/imports_test.go)). `NewStore` takes exactly
  one, so wiring that leaves eval jobs out does not compile.
- `LoadFor` and `ValidateFor` are the one check of a factory against a control plane's
  configuration. `jidoka start`, `jidoka reload`, the web app's factory changes and
  `jidoka factory check` all use them, so they agree on what loads.
- A factory's problems are all reported, joined, each file's under its path in the factory:
  every agent's, then every pipeline's once the agents parse, every skill's, overlay's and
  automation's, and every `Validate` problem (`TestFromSourcesReportsEveryFilesProblem`,
  `TestValidateReportsEveryProblem`).
- `FromSources` validates exactly as `Load` does (`TestFromSourcesValidatesLikeLoad`). Trigger
  and `on_merge` cycles are checked after `extends` is expanded. Every name in a trigger's
  `pipelines` is an edge of that check, and its required inputs are left to the control plane,
  since the entries of its file give them (`TestEveryPipelineATriggerMayStartCountsForTheCycleCheck`).
- A pipeline's merge policy comes from its own last `jidoka merge` step, never from a run
  (`MergePolicy`).
- A pipeline that merges has a merge gate run, named by `merge_gate_run:`, and its merge step is
  in it ([ADR 0019](../../docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)). A step
  named `checkout` comes before it, and no gate is in it or just before it. `BeforeMergeGate` is
  what every other run carries out and `MergeGate` what the merge gate run carries out.
  `WithOverride` leaves the merge gate run's steps as the factory says (`merge_test.go`).
- An override an agent cannot run with is refused where it is set: `FromSources` checks each
  pipeline's steps, `Validate` each automation, and `Pipeline.CheckOverride` what a job asks for
  (`TestAnOptionItsAgentsHarnessDoesNotTakeIsRefused`).
- A pipeline's `retry:` block (`Pipeline.Retry`, `retry.go`) holds what its YAML says, field by
  field after `extends`: a field it leaves out is nil, and the engine fills in the default
  (`retry_test.go`). `retries` is from 0 to `MaxRetries` and `backoff` from 0s to an hour
  (`load_errors_test.go`).
- A pipeline's `push_guard:` block (`push_guard.go`) is kept the same way, and `PushGuard.Policy`
  fills in `ship.DefaultPushGuard`. No field turns off the search for secrets.
- `budget:` on a pipeline inherits through `extends` unit by unit, as on a step that overrides
  the base's. Only a step that runs a command takes one, and an empty `budget:` is refused
  (`budget_test.go`). An automation file takes `budget:` and `daily_budget:` the same way.
- Every run carries `agents/`, `prompts/`, `scripts/` and `skills/` with one project overlay
  applied, so together with every overlay they stay under 4 MiB.
- Each folder in `skills/` is a skill, with files at any depth. A factory loads only when each
  skill has a `SKILL.md` whose front matter gives a description and the folder's name, and each
  relative link in its Markdown leads to a file in `skills/`. A problem names the skill
  (`skills_test.go`). A file beside the skill folders is not part of the factory.
- A project overlay, `projects/<repo>/`, holds only `prompts/<name>.md` and `skills/<skill>/`
  files, and `<repo>` is a repository as stored (`owner/name` on github.com, `host/owner/name`
  elsewhere). Any other file in a project's folder stops the factory. `Overlays` keys the files
  by the shared path they overlay, so `FilesFor` hands a runner only shared paths: an overlay
  prompt follows the shared one, and an overlay skill replaces the shared skill's whole folder.
  The skills a project ends up with pass `CheckSkills`, and a problem names the project
  (`overlay_test.go`). An overlay for a repository Jidoka does not work on loads.
- Setting a home repository and removing a project lock every row of `projects` and run the
  caller's check on the projects after the change, so no project can name a repository that another
  request removes (`TestAHomeRepositoryIsNeverRemovedWhileAProjectTakesIt`). The rules themselves are
  `config.CheckHomes`.
- A prune never deletes a snapshot that a queued or running run uses, or that an eval job keeps.
  `UseSnapshot` shares the row's lock (`FOR KEY SHARE`), or inserts the row, in the transaction
  that queues the run or creates the eval job, so queues of one factory never wait for each other.
  A prune locks the stale rows (`FOR UPDATE`) before it asks which snapshots are in use, so it
  waits for those queues to commit (`TestAPruneKeepsTheSnapshotARunIsBeingQueuedWith`,
  `TestARunQueuedWhileAPruneDeletesItsSnapshotStoresItAgain`,
  `TestQueuesFromOneFactoryDoNotWaitForEachOther`, `TestPruneDeletesSnapshotsNothingNeedsAnymore`,
  `TestAPruneKeepsTheSnapshotAnEvalJobKeepsUntilTheJobIsGone`). A queue moves `used_at` on only
  when it is older than a quarter of `SnapshotGrace`, and a prune adds that quarter to the grace.

## Tests

- `go test ./internal/factory` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
