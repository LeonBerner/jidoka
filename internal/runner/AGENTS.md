# internal/runner

A run's workspace, its steps as supervised processes, and its event log. Every runner kind
uses it.

## Owns

- `internal/runner`: preparing the workspace and private home, running each step, the event log
  (`events.jsonl`), reading the control files that a step leaves, gate checkpoints and the merge
  hand-off pipe.
- `RunInside`, the run that a Docker or Kubernetes container makes from its `request.json`, with
  `WriteResult`, which writes its `result.json` whole or not at all.
- `Credentials` and `RunCredentials` (`credentials.go`): what a run holds in place of the runner's
  credentials and its forge token, over the [egress proxy](../egress/AGENTS.md).
- `WarmStore` (`warm.go`): the warm workspaces a local or Docker runner keeps under
  `<data_directory>/warm/`, and the copy that each run starts from. The parts of a build are in
  `warmbuild.go`. A runner whose sandboxes share no disk with it runs two of those parts in a
  sandbox:
  `WarmCloner.CloneInside` with the token, then `SetUpInside` in a process without it. `StartKept`
  (`warmkept.go`) finds or builds what such a runner keeps, once for each key.
- The host half of the exchange, which the Docker and Kubernetes connectors share: `Spool`
  (`spool.go`), `TailLines` (`tail.go`), `EndedState`, `MaxResultBytes`, `LimitedWriter` and
  `CheckTokenLasts`. Each connector keeps its own start, wait and stop, which share no shape. A
  new runner kind builds its `Execute` from these parts and `RunInside`.

## Invariants

- `workspaceGit` is the only way runner code runs git (`TestOnlyWorkspaceGitRunsGit`). It turns
  off hooks, filters, drivers, helpers, signing and command-running transports, and never looks
  inside submodules, because a step can write anything into `.git`. It sends the forge token only
  when it fetches a checkpoint's base, and only for the job's repository (`withForge`,
  `TestResumeFetchesAnOrphanedBaseWithTheForgeToken`).
- Treat a step's control directory as hostile. Read control files through `readControlBytes`,
  which opens only a regular file within a size limit. Write and remove them through
  `writeControlFile` and `removeControlFile`, which follow no link that a step left
  (`TestARestoredControlFileReplacesALinkAStepLeft`).
- A run reports each review that its steps left once, with the head that the review judged and
  the last marks on its findings (`reviewLog` in `reviews.go`). The run looks after every step,
  because a later step overwrites `review.json` and moves the head. It masks each text before it
  cuts it (`reviews_test.go`).
- Only a run with `RunRequest.FailedCheck` reads `check-cause.json`, after each step, through
  `ship.ParseCheckCause`. A valid cause other than `regression` ends the run after that step with
  nothing pushed. The log names a file that is not valid once, and the file changes nothing
  (`check_cause_test.go`).
- `usage.json` has its own bound, `maxUsageFile` (1 MiB), because an agent's 512 tool calls
  outgrow the 64 KiB of a control file (`TestAStepWithManyToolCallsKeepsItsUsage`).
- A step gets `JIDOKA_BUDGET`: the smaller of its own budget and what the request's budget left
  after the steps before it. It never gets a budget inherited from the runner. The runner, not the
  agent, decides that a step went over. After the step, the runner adds the step's usage. When
  either cap is passed, it fails the run there with `OverBudget` and a checkpoint, even when the
  step succeeded (`budget_test.go`).
- A spool keeps only whole JSON lines whose sequence follows the last one it kept, within
  `MaxEventLineBytes` and `MaxEventLogBytes`. A step can write into its own event log, so a
  connector writes a run's events only through `Spool` (`spool_test.go`,
  `TestOnlyTheNextEventReachesTheSpool` in `internal/kuberunner`).
- `PrepareWorkspace` writes the certificates that steps trust into the control directory's
  `certificates/`. It sets the variables from which tools read the certificates and the proxy. `RunInside` takes the
  run's `egress.Access` from `JIDOKA_EGRESS`, which no step gets.
- Each repository in the request's `Read` has a token and a placeholder of its own, in the same
  order everywhere. On GitHub alone, the runner's `GH_TOKEN` stands in for a missing token
  (`TestTheRunnersTokenReadsOnlyGitHubRepositories`). `JIDOKA_READ_TOKENS` carries the tokens into
  a container, and no step gets that variable. A clone of one of these repositories belongs at
  `runnerv1.ReadDirectory`. `RunSteps` has the local sandbox keep the clone from changing after the
  step that made it. Only the home repository must come with a commit. The runner tells steps of
  every other entry in `JIDOKA_READ_REPOS`, and of the request's `Unreadable` in
  `JIDOKA_UNREADABLE_REPOS` (`TestStepsAreToldOfTheProjectsTheyMayRead`).
- The request's `Siblings` reach every step as JSON in `JIDOKA_SIBLINGS`, which is empty when there
  are none. A sibling that fails `runnerv1.ValidateSibling` stops the run. The sandbox protects each
  clone of a sibling's branch at `runnerv1.BranchDirectory` as it does the other clones
  (`TestStepsAreToldOfTheSiblings`).
- A new forge token goes to the proxy, never into a step's environment, so a step's placeholder
  stays the same for the whole run (`TestEachStepStartsWithAFreshForgeToken`).
- An agent gets the token that only reads: the request's `AgentToken`, or, for a run on the
  runner's own `GH_TOKEN`, its `JIDOKA_READ_TOKEN` (`TestAgentsGetATokenThatOnlyReads`). The token
  has a placeholder of its own, and every step gets it as `JIDOKA_FORGE_AGENT_TOKEN`. A step whose
  whole command is `jidoka agent <name>` gets it in place of the forge token's variables
  (`TestAnAgentStepGetsTheTokenThatOnlyReads`, `TestAnAgentReadsTheRepositoryAndCannotPushToIt`).
  A container gets it as `JIDOKA_FORGE_AGENT_TOKEN` from its connector, never from its own
  `JIDOKA_READ_TOKEN`.
- `HardenedGitEnvironment` gives `jidoka push` the overrides that `workspaceGit` uses, before the
  step's own command-line config. So a push runs no program that the repository's `.git` names.
- No secret leaves a run in its output or report. Each stream of a step goes through a
  `runnerv1.Masker`. `maskResult` masks the error, the summary, the gate details, the route, the
  push guard findings, and the held-out tests' command and output. It masks them with every value
  that a step got or that the proxy sent for it (`TestRunOutputAndTheReportHideSecrets`,
  `TestARouteThatIsNotValidSaysWhyAndHidesSecrets`, `TestHeldOutTestOutputHidesSecrets`).
- Only the step that fails says that its push was held. The runner removes `push-held.json` before
  each step, and reads it through `readControlBytes` after a failure. The runner treats `retry-at`
  the same way. A step that exits 75 reports `retry-at`, with the `usage_limit` in `usage.json`, as
  `RunResult.UsageLimit`, and only with a reset ahead (`usage_limit.go`, `usage_limit_test.go`).
  `JIDOKA_PUSH_ALLOWED_BY` goes only to the step that a run resumes from (`push_guard_test.go`).
- Only a step whose whole command is `jidoka merge` (`runnerv1.ParseMergeStep`) gets the hand-off
  pipe on fd 3, and it accepts exactly one `Ship` with no unknown fields. The runner opens the
  pipe for that step alone and closes it when the step ends, so nothing an earlier step left
  running can hand a pull request over (`handoff.go`). `$JIDOKA_DIR/bin` comes first on `PATH`.
  The local sandbox keeps `bin/`, `agents/`, `prompts/`, `scripts/`, `skills/` and
  `certificates/` read-only (`workspace.go`).
- With `Workspace.User` set, every step runs as that user. So do the git commands that
  `workspaceGit` runs and the `ps` scan for a step's detached processes. The user owns what the runner writes for
  steps: the run's directory, restored control files and a checkpoint's temporary index
  (`local_step_user_linux_test.go` in `internal/agentrunner`).
- A step's home is private to its run. The exception is a runner that is unsandboxed and in login
  mode: there the home is the user's own, and `PrepareWorkspace` seeds nothing. For a sandboxed
  login run, `seedHome` copies only `loginFiles` and the paths that the runner lists. It refuses a
  symbolic link at any depth, and copies nothing back (`TestLoginRunLeavesTheRealHomeAndLaterRunsAlone` in
  `internal/agentrunner`). Add a harness's login file to `loginFiles` only when it is a plain
  file in the home.
- `codex exec` reads no key from its environment. So when the steps get `OPENAI_API_KEY`,
  `PrepareWorkspace` logs Codex in. It pipes the key on stdin to the runner's own
  `codex login --with-api-key`. It never does this when `SharedHome` says that the home is the
  user's own (`codexlogin_test.go`, `TestUnsandboxedLoginRunLeavesTheUsersCodexLogin`). A failed
  login fails the run. Its error holds no output, because the output could echo the key.
- A timeout or cancel stops the step's whole process tree: SIGTERM, then a kill after
  `stopGrace`.
- With `Workspace.Owners` set, a step's owner marker is on disk before the step starts. A step
  whose marker the runner cannot record never starts. `OwnerRecord.Stop` finds what a crashed runner left
  by those markers alone, never by a run ID or a command line. It stops their process groups and
  descendants too, because `ps` on macOS hides the environment of a step's shell
  (`local_recover_test.go` in `internal/agentrunner`).
- A step and everything it starts run at niceness 10 (`stepNiceness`), so steps cannot starve the
  control plane of CPU. A failure to lower it is a `process.priority_unchanged` event, never a
  failed run (`TestAStepAndWhatItStartsRunAtALowerPriority`).
- A step that fails or times out after `checkout` saves a checkpoint, except in a merge gate run
  (`canCheckpointStep`). A checkpoint over `runnerv1.MaxPatchBytes` fails closed. The runner never
  cuts it short.
- A merge gate run (`RunRequest.HeadSHA` set) saves no checkpoint, and its steps get the head
  as `JIDOKA_HEAD_SHA`. A head that is not a full commit SHA fails the run before any step.
- Only an eval job's runs have `RunRequest.BaseSHA`. In such a run, a step whose whole command is
  `jidoka agent <name>` gets none of the forge token's variables. So its agent cannot fetch what
  came after the base (`TestAnEvalJobsAgentStepRunsWithoutTheForgeToken`). Only an
  eval job's merge gate run gets `JIDOKA_REPLAY_PR`.
- However a run ends, it reports the `route.json` that its agent left, or why the file is not
  valid. It also reports the `holdout.json` that `jidoka holdout` left. It reads both through
  `readControlBytes` (`TestARunReportsItsHeldOutTestsHoweverItEnds`). It reports the committed
  change since the commit that the job started from, which a step gets as `JIDOKA_BASE_SHA`. It
  reports nothing for a change that git cannot measure (`change_test.go`).
- A step's `TraceParent` becomes its `TRACEPARENT`, and a step without one gets none, even when
  the base environment has one (`TestAStepGetsItsTraceParentAndReportsWhenItStarted`).
- A run never fails because of its warm workspace. The runner discards a setup that fails, that
  leaves a change that git does not ignore, or that leaves the run's token or a value of `env` in
  any file. Then the run starts cold. The setup gets none of the run's secrets (`warm_test.go`).
- A ready warm workspace never changes, and no step ever gets it: each run gets a copy. A build
  holds its project's lock and renames its directory into place whole. A copy holds the shared
  lock. A removal moves the workspace aside first, and skips a workspace in use.
- Remove what a run wrote with `RemoveAll`, never `os.RemoveAll`. A step can leave directories that
  no one can write, as Go's module cache does (`TestARunLeavesNothingItMadeReadOnly` in
  `internal/agentrunner`).

## Tests

- `go test ./internal/runner` (contract). It sets its own git config, so commit signing does not
  matter. The process tests run on macOS and Linux only. The sandboxed checkpoint test skips
  where the sandbox cannot run.
