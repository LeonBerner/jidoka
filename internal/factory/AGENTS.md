# internal/factory

The factory module loads a team's pipelines, agents, prompts, scripts, skills, project overlays
and automations. It also stores what the web app adds to them.

## Owns

- **Loading.** `Load` and `FromSources` read and validate a `factory/` directory. `ReadSources`
  reads a factory directory's files without parsing them, so the control plane can show edits
  that do not load yet.
- **Upgrades.** `Upgrade` installs what `Shipped` holds against the manifest: the starter factory
  from `examples/factory` and each skill's folder from `skills/`.
- **Prices.** `prices.yaml` (`prices.go`) is the price table that `jidoka agent` uses to price an
  agent's tokens when its harness reports no cost. It is a source, so a run's snapshot holds it.
  No step reads it as a file: a run carries it as `RunRequest.Prices`.
- **Evals.** `Touched` (`touched.go`) names the pipelines that a candidate factory's changes
  touch. An eval replays those pipelines.
- **Skills.** `CheckSkills` and `ParseSkill` (`skills.go`) are the one check of a skill.
  `internal/archtest` runs it on the repository's `skills/`.
- **Tables.** The module owns `automations`, `projects` and `factory_snapshots`.

A project that a person adds in the web app keeps four settings in its row:

| Setting | Column | Setter |
| --- | --- | --- |
| Its cap | `max_running_jobs` | `SetProjectCap` |
| Its home repository | `home` | `SetProjectHome` |
| Whether it auto-merges | `auto_merge` | `SetProjectAutoMerge` |
| Its daily budget | `daily_budget` | `SetProjectDailyBudget` |

`config.yaml` holds all four for the projects that it lists. A saved automation keeps its
`budget` and `daily_budget` as JSON. The store refuses a stored budget that caps nothing
(`TestSavedBudgetsAreKept`).

## Invariants

### Ownership

- **The tables are private.** No other module reads or writes these tables. The factory asks
  which snapshots are in use only through its one `SnapshotUser`, the jobs store. The jobs store answers for queued and running runs and for eval jobs. Held by
  [`internal/archtest`](../archtest/imports_test.go).
- **One snapshot user.** `NewStore` takes exactly one `SnapshotUser`. Wiring that leaves eval
  jobs out does not compile.

### Loading and checks

- **One check of a factory.** `LoadFor` and `ValidateFor` are the one check of a factory against
  a control plane's configuration. `jidoka start`, `jidoka reload`, the web app's factory changes
  and `jidoka factory check` all use them, so they agree on what loads.
- **Every problem at once.** The factory reports all of a factory's problems, joined, with each
  file's problems under its path. It reports every agent's problems first. Once the agents
  parse, it reports every pipeline's. Then it reports every skill's, overlay's and automation's
  problems, and every `Validate` problem. Held by `TestFromSourcesReportsEveryFilesProblem` and
  `TestValidateReportsEveryProblem`.
- **Sources load like files.** `FromSources` validates exactly as `Load` does. Held by
  `TestFromSourcesValidatesLikeLoad`.
- **Cycles after `extends`.** The factory checks trigger and `on_merge` cycles after it expands
  `extends`. Every name in a trigger's `pipelines` is an edge of that check. The check leaves the
  required inputs of those pipelines to the control plane, because the entries of the trigger's
  file give them. Held by `TestEveryPipelineATriggerMayStartCountsForTheCycleCheck`.
- **Overrides fail where they are set.** The factory refuses an override that an agent cannot run
  with, at the place where the override is set. `FromSources` checks each pipeline's steps,
  `Validate` checks each automation, and `Pipeline.CheckOverride` checks what a job asks for.
  Held by `TestAnOptionItsAgentsHarnessDoesNotTakeIsRefused`.

### Pipelines

- **Merge policy from the pipeline.** A pipeline's merge policy comes from its own last
  `jidoka merge` step, never from a run (`MergePolicy`). A run's agents can reach every file
  that the run writes, so the policy cannot come from there.
- **The merge gate run.** A pipeline that merges has a merge gate run, named by
  `merge_gate_run:`, and its merge step is in that run
  ([ADR 0019](../../docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)). A step named
  `checkout` comes before the merge step. No gate is in the merge gate run or just before it.
  Held by `merge_test.go`.
- **Where a gate sends a job back.** `Pipeline.SendBackTo` names the step for each gate that has
  one. The factory finds it after `extends`, and refuses a step that the job cannot run again
  safely. It stays out of the runner's protocol, because only the control plane reads it. Held by
  `send_back_test.go`.
- **Run parts.** `BeforeMergeGate` is what every other run carries out, and `MergeGate` is what
  the merge gate run carries out. `WithOverride` leaves the merge gate run's steps as the factory
  says, so a job's override never changes the merge. Held by `merge_test.go`.
- **Retries.** A pipeline's `retry:` block (`Pipeline.Retry`, `retry.go`) holds what its YAML
  says, field by field after `extends`. A field that it leaves out is nil, and the engine fills in
  the default. Held by `retry_test.go`.
- **Retry limits.** `retries` is from 0 to `MaxRetries`, and `backoff` is from 0s to an hour.
  Held by `load_errors_test.go`.
- **Push guard.** The factory keeps a pipeline's `push_guard:` block (`push_guard.go`) the same
  way, and `PushGuard.Policy` fills in `ship.DefaultPushGuard`. No field turns off the search
  for secrets.
- **Budget inheritance.** `budget:` on a pipeline inherits through `extends` unit by unit. A step
  that overrides the base's step inherits it the same way. An automation file takes `budget:` and
  `daily_budget:` the same way. Held by `budget_test.go`.
- **Budget limits.** Only a step that runs a command takes a `budget:`. The factory refuses an
  empty `budget:`, because it would cap nothing. Held by `budget_test.go`.

### Files that a run carries

- **Size.** Every run carries `agents/`, `prompts/`, `scripts/` and `skills/` with one project
  overlay applied. Together with every overlay, they must stay under 4 MiB.
- **Skills.** Each folder in `skills/` is a skill, with files at any depth. A file beside the
  skill folders is not part of the factory.
- **Skill checks.** A factory loads only when each skill has a `SKILL.md` whose front matter gives
  a description and the folder's name. Each relative link in the skill's Markdown must also lead
  to a file in `skills/`. A problem names the skill. Held by `skills_test.go`.
- **Project overlays.** A project overlay, `projects/<repo>/`, holds only `prompts/<name>.md` and
  `skills/<skill>/` files. `<repo>` is a repository as stored: `owner/name` on github.com, and
  `host/owner/name` elsewhere. Any other file in a project's folder stops the factory. An overlay
  loads even for a repository that Jidoka does not work on. Held by `overlay_test.go`.
- **Overlays use shared paths.** `Overlays` keys the files by the shared path that they overlay,
  so `FilesFor` hands a runner only shared paths. An overlay prompt follows the shared one. An
  overlay skill replaces the shared skill's whole folder. The skills that a project ends up with
  pass `CheckSkills`, and a problem names the project. Held by `overlay_test.go`.

### Projects and snapshots

- **Homes stay consistent.** Setting a home repository and removing a project both lock every row of
  `projects`. Both run the caller's check on the projects after the change, so no project can name a
  repository that another request removes. `config.CheckHomes` holds the rules themselves. Held by
  `TestAHomeRepositoryIsNeverRemovedWhileAProjectTakesIt`.
- **A prune keeps snapshots in use.** A prune never deletes a snapshot that a queued or running
  run uses, or that an eval job keeps. `UseSnapshot` shares the row's lock (`FOR KEY SHARE`), or
  inserts the row, in the transaction that queues the run or creates the eval job. Because the
  lock is shared, queues of one factory never wait for each other.
- **A prune waits for queues.** A prune locks the stale rows (`FOR UPDATE`) before it asks which
  snapshots are in use. It then waits for those queues to commit. Held by
  `TestAPruneKeepsTheSnapshotARunIsBeingQueuedWith`,
  `TestARunQueuedWhileAPruneDeletesItsSnapshotStoresItAgain`,
  `TestQueuesFromOneFactoryDoNotWaitForEachOther`,
  `TestPruneDeletesSnapshotsNothingNeedsAnymore` and
  `TestAPruneKeepsTheSnapshotAnEvalJobKeepsUntilTheJobIsGone`.
- **`used_at` and the grace.** A queue moves `used_at` on only when it is older than a quarter
  of `SnapshotGrace`. So most queues only read the row, and the queues of one factory do not wait
  for each other to write it. A prune adds that quarter to the grace, so the grace still runs from
  the last queue.

## Tests

- `go test ./internal/factory` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set)
