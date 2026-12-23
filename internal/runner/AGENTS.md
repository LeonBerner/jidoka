# internal/runner

This module runs one run on a runner. It prepares the workspace, runs each step as a supervised
process and keeps the run's event log. Every runner kind uses it.

## Owns

- **The run.** `internal/runner` prepares the workspace and the private home, and runs each step.
  It keeps the event log (`events.jsonl`) and reads the control files that a step leaves. It
  also owns gate checkpoints and the merge hand-off pipe.
- **The run in a container.** `RunInside` is the run that a Docker or Kubernetes container makes
  from its `request.json`. `WriteResult` writes its `result.json` whole or not at all, signed with
  the run's `ResultKey` (`resultkey.go`).
- **Credentials.** `Credentials` and `RunCredentials` (`credentials.go`) are what a run holds in
  place of the runner's credentials and its forge token. The run uses them over the
  [egress proxy](../egress/AGENTS.md).
- **Warm workspaces.** `WarmStore` (`warm.go`) keeps the warm workspaces of a local or Docker
  runner under `<data_directory>/warm/`, and makes the copy that each run starts from. The parts
  of a build are in `warmbuild.go`. Some runners have sandboxes that share no disk with them.
  Such a runner runs two parts in a sandbox: `WarmCloner.CloneInside` with the token, then
  `SetUpInside` in a process without it. `StartKept` (`warmkept.go`) finds or builds what such a
  runner keeps, once for each key.
- **The host half of the exchange.** The Docker and Kubernetes connectors share `Spool`
  (`spool.go`), `TailLines` (`tail.go`), `EndedState`, `MaxResultBytes`, `LimitedWriter` and
  `CheckTokenLasts`. Each connector keeps its own start, wait and stop, because these share no
  shape. A new runner kind builds its `Execute` from these parts and `RunInside`.

## Invariants

### Git and control files

- `workspaceGit` is the only way that runner code runs git. It turns off hooks, filters,
  drivers, helpers, signing and transports that run commands. It never looks inside submodules,
  because a step can write anything into `.git` (`TestOnlyWorkspaceGitRunsGit`).
- `workspaceGit` sends the forge token only when it fetches the base of a checkpoint, and only for
  the job's repository (`withForge`, `TestResumeFetchesAnOrphanedBaseWithTheForgeToken`).
- `HardenedGitEnvironment` gives `jidoka push` the same overrides that `workspaceGit` uses, before
  the step's own command-line config. A push therefore runs no program that the repository's
  `.git` names.
- Read a file that a step can write through `OpenRegular` or `ReadRegular`. They refuse a link and
  a file that is not regular. The Docker connector reads its exchange directory through them.
- Treat the control directory of a step as hostile. Read a control file through
  `readControlBytes`, which opens only a regular file within a size limit. Write and remove
  control files through `writeControlFile` and `removeControlFile`, which follow no link that a
  step left (`TestARestoredControlFileReplacesALinkAStepLeft`).
- `usage.json` has its own bound, `maxUsageFile` (1 MiB), because an agent's 512 tool calls
  outgrow the 64 KiB of a control file (`TestAStepWithManyToolCallsKeepsItsUsage`).
- Remove what a run wrote with `RemoveAll`, never `os.RemoveAll`. A step can leave directories
  that no one can write, as the module cache of Go does
  (`TestARunLeavesNothingItMadeReadOnly` in `internal/agentrunner`).

### What a run reports

- A run reports each review that its steps left once. The report has the head that the review
  judged and the last marks on its findings (`reviewLog` in `reviews.go`). The run looks after
  every step, because a later step overwrites `review.json` and moves the head. It masks each
  text before it cuts it (`reviews_test.go`).
- Whatever way a run ends, it reports the `route.json` that its agent left, or why the file is not
  valid. It also reports the `holdout.json` that `jidoka holdout` left. It reads both through
  `readControlBytes` (`TestARunReportsItsHeldOutTestsHoweverItEnds`).
- A run reports the last valid `score.json` that its steps left, with the step that wrote it
  (`scoreLog` in `scores.go`). A file that is not valid gives no score and never fails the run. The
  log says why once (`scores_test.go`).
- A run reports the committed change since the commit that the job started from. A step gets
  that commit as `JIDOKA_BASE_SHA`. The run reports nothing for a change that git cannot measure
  (`change_test.go`).
- No secret leaves a run in its output or its report. Each stream of a step goes through a
  `runnerv1.Masker`. `maskResult` masks the error, the summary, the gate details and the route. It
  also masks the findings of the push guard, and the command and output of the held-out tests. It
  masks them with every value that a step got or that the proxy sent for it
  (`TestRunOutputAndTheReportHideSecrets`, `TestARouteThatIsNotValidSaysWhyAndHidesSecrets`,
  `TestHeldOutTestOutputHidesSecrets`).
- Only a run with `RunRequest.FailedCheck` reads `check-cause.json`. It reads the file after each
  step, through `ship.ParseCheckCause`. A valid cause other than `regression` ends the run after
  that step, with nothing pushed. The log names a file that is not valid once, and that file
  changes nothing (`check_cause_test.go`).
- Only the step that fails says that its push was held. The runner removes `push-held.json`
  before each step, and reads it through `readControlBytes` after a failure. The runner treats
  `retry-at` the same way. `JIDOKA_PUSH_ALLOWED_BY` goes only to the step that a run resumes from
  (`push_guard_test.go`).
- A step that exits 75 reports `retry-at`, with the `usage_limit` in `usage.json`, as
  `RunResult.UsageLimit`. It does so only when the reset is ahead (`usage_limit.go`,
  `usage_limit_test.go`).
- A spool keeps only whole JSON lines whose sequence follows the last line that it kept, within
  `MaxEventLineBytes` and `MaxEventLogBytes`. A step can write into its own event log, so a
  connector writes the events of a run only through `Spool` (`spool_test.go`,
  `TestOnlyTheNextEventReachesTheSpool` in `internal/kuberunner`).

### The runner in a container

- In a container the steps run as the same user as the runner. So the connector makes a new
  `ResultKey` for each run, and refuses each result that the key did not sign
  (`TestOnlyTheRunsKeyOpensItsResult`). The runner in the container takes the key before any step
  starts, and removes it from the exchange directory (`TakeResultKey`).
- `jidoka inside` calls `HideFromSteps` before it reads the key. A step then cannot trace the
  runner, or read its memory, descriptors or environment (`TestTheRunnerHidesFromSteps`).
- `jidoka inside run` and `jidoka inside docker` start only as the first process of the container
  (`FirstProcess`). The kernel then gives a step no signal that kills or stops the runner.

### Budgets

- A step gets `JIDOKA_BUDGET`: the smaller of its own budget and what is left of the budget of
  the request after the steps before it. A step never gets a budget from the runner.
- The runner, not the agent, decides that a step went over. After the step, the runner adds the
  usage of the step. When either cap is passed, it fails the run there with `OverBudget` and a
  checkpoint, even when the step succeeded (`budget_test.go`).

### Tokens and certificates

- `PrepareWorkspace` writes the certificates that steps trust into `certificates/` in the control
  directory. It sets the variables from which tools read the certificates and the proxy.
  `RunInside` takes the `egress.Access` of the run from `JIDOKA_EGRESS`, which no step gets.
- A new forge token goes to the proxy, never into the environment of a step. The placeholder of a
  step therefore stays the same for the whole run (`TestEachStepStartsWithAFreshForgeToken`).
- Each repository in the `Read` of the request has a token and a placeholder of its own, in the
  same order everywhere. On GitHub alone, the `GH_TOKEN` of the runner stands in for a missing
  token (`TestTheRunnersTokenReadsOnlyGitHubRepositories`).
- `JIDOKA_READ_TOKENS` carries the read tokens into a container, and no step gets that variable.
  A clone of one of these repositories belongs at `runnerv1.ReadDirectory`. `RunSteps` has the
  local sandbox keep the clone from changing after the step that made it.
- Only the home repository must come with a commit. The runner tells the steps about every other
  entry in `JIDOKA_READ_REPOS`, and about the `Unreadable` of the request in
  `JIDOKA_UNREADABLE_REPOS` (`TestStepsAreToldOfTheProjectsTheyMayRead`).
- The `Siblings` of the request reach every step as JSON in `JIDOKA_SIBLINGS`, which is empty
  when there are none. A sibling that fails `runnerv1.ValidateSibling` stops the run. The sandbox
  protects each clone of the branch of a sibling at `runnerv1.BranchDirectory`, as it protects the
  other clones (`TestStepsAreToldOfTheSiblings`).
- An agent gets the token that only reads. That token is the `AgentToken` of the request or, for a
  run on the runner's own `GH_TOKEN`, its `JIDOKA_READ_TOKEN`
  (`TestAgentsGetATokenThatOnlyReads`). The token has a placeholder of its own, and every step gets
  it as `JIDOKA_FORGE_AGENT_TOKEN`.
- A step whose whole command is `jidoka agent <name>` gets the read token in place of the
  variables of the forge token (`TestAnAgentStepGetsTheTokenThatOnlyReads`,
  `TestAnAgentReadsTheRepositoryAndCannotPushToIt`). A container gets `JIDOKA_FORGE_AGENT_TOKEN`
  from its connector, never from its own `JIDOKA_READ_TOKEN`.

### The merge hand-off

- Only a step whose whole command is `jidoka merge` (`runnerv1.ParseMergeStep`) gets the hand-off
  pipe on fd 3. The pipe accepts exactly one `Ship`, with no unknown fields.
- The runner opens the pipe for that step alone and closes it when the step ends (`handoff.go`).
- A merge step runs the runner's own `jidoka` with no shell (`mergeCommand`). Its `PATH` leaves
  out `bin/` and `scripts/`, so no program that an earlier step put there runs with the pipe
  (`TestAMergeStepRunsJidokaItself`).
- With `Workspace.EndStrays` set, the runner ends what the earlier steps left running before a
  merge step. A merge step whose strays the runner cannot end does not run
  (`TestStraysEndBeforeTheMergeStep`). `RunInside` sets it in the first process of a container.
- `$JIDOKA_DIR/bin` comes first on `PATH`. The local sandbox keeps `bin/`, `agents/`, `prompts/`,
  `scripts/`, `skills/` and `certificates/` read-only (`workspace.go`).

### Merge gate runs and eval jobs

- A merge gate run (`RunRequest.HeadSHA` set) saves no checkpoint, and its steps get the head as
  `JIDOKA_HEAD_SHA`. A head that is not a full commit SHA fails the run before any step.
- Only the runs of an eval job have `RunRequest.BaseSHA`. In such a run, a step whose whole
  command is `jidoka agent <name>` gets none of the variables of the forge token. Its agent
  therefore cannot fetch what came after the base
  (`TestAnEvalJobsAgentStepRunsWithoutTheForgeToken`).
- Only the merge gate run of an eval job gets `JIDOKA_REPLAY_PR`.
- The runs of a forked job have `RunRequest.StartSHA`, and its steps get it as `JIDOKA_START_SHA`.
  Its agents keep the token that reads, unlike those of an eval job.

### Steps as processes

- With `Workspace.User` set, every step runs as that user. The git commands that `workspaceGit`
  runs and the `ps` scan for the detached processes of a step run as that user too.
- With `Workspace.User` set, the user owns what the runner writes for steps. That is the run's
  directory, the restored control files and the temporary index of a checkpoint
  (`local_step_user_linux_test.go` in `internal/agentrunner`).
- A timeout or a cancel stops the whole process tree of the step: SIGTERM, then a kill after
  `stopGrace`.
- The runner reads the process table without a child process: `/proc` on Linux and the
  `kern.proc.all` sysctl on macOS. A signal to the runner's process group or cgroup therefore
  cannot stop the scan (`TestCleanupSurvivesSIGTERMToTheRunnersGroup`). The owner scan needs
  `ps`, so it runs in a process group of its own. A signal can still stop `ps` while it starts, so
  the runner starts it again for up to 2 seconds.
- When a scan fails, the runner still kills the step's group and all that the other scan found.
  The cleanup then reports the failed scan, and the run fails, not cancelled.
- With `Workspace.Owners` set, the owner marker of a step is on disk before the step starts. A
  step whose marker the runner cannot record never starts.
- `OwnerRecord.Stop` finds what a crashed runner left by the owner markers alone, never by a run
  ID or a command line. It also stops their process groups and descendants, because `ps` on
  macOS hides the environment of the shell of a step (`local_recover_test.go` in
  `internal/agentrunner`).
- A step and everything that it starts run at niceness 10 (`stepNiceness`), so steps cannot
  starve the control plane of CPU. On Linux the runner sets it just after the start. A failure
  to lower it is a `process.priority_unchanged` event, never a failed run. On macOS a niceness
  set during the exec of the step is lost, so the step starts through `/usr/bin/nice`
  (`priority_darwin.go`, `TestAStepAndWhatItStartsRunAtALowerPriority`).
- The `TraceParent` of a step becomes its `TRACEPARENT`. A step without one gets none, even when
  the base environment has one (`TestAStepGetsItsTraceParentAndReportsWhenItStarted`).
- A step that fails or times out after `checkout` saves a checkpoint, except in a merge gate run
  (`canCheckpointStep`). A checkpoint over `runnerv1.MaxPatchBytes` fails closed. The runner
  never cuts it short.
- A checkpoint holds no secret that `runnerv1.FindSecrets` finds (`withoutSecrets`). The runner
  masks the control files. It saves no checkpoint when a commit or an uncommitted change adds a
  secret, because a mask would break the patch. A checkpoint from a step whose push was held keeps
  its commits, so that a person can still allow the push (`checkpoint_secrets_test.go`).

### The home of a step

- The home of a step is private to its run. The exception is a runner that is unsandboxed and in
  login mode. There the home is the user's own home, and `PrepareWorkspace` seeds nothing.
- For a sandboxed login run, `seedHome` copies only `loginFiles` and the paths that the runner
  lists. It refuses a symbolic link at any depth, and copies nothing back
  (`TestLoginRunLeavesTheRealHomeAndLaterRunsAlone` in `internal/agentrunner`). Add the login
  file of a harness to `loginFiles` only when it is a plain file in the home.
- `codex exec` reads no key from its environment. When the steps get `OPENAI_API_KEY`,
  `PrepareWorkspace` therefore logs Codex in. It pipes the key on stdin to the runner's own
  `codex login --with-api-key`.
- `PrepareWorkspace` never logs Codex in when `SharedHome` says that the home is the
  user's own home (`codexlogin_test.go`, `TestUnsandboxedLoginRunLeavesTheUsersCodexLogin`). A
  failed login fails the run. Its error holds no output, because the output could echo the key.

### Warm workspaces

- A run never fails because of its warm workspace. The runner discards a setup that fails, or
  that leaves a change that git does not ignore. It also discards a setup that leaves the token
  of the run or a value of `env` in any file. The run then starts cold.
- The setup gets none of the secrets of the run (`warm_test.go`).
- A ready warm workspace never changes, and no step ever gets it: each run gets a copy. A build
  holds the lock of its project and renames its directory into place whole. A copy holds the
  shared lock. A removal moves the workspace aside first, and skips a workspace that is in use.

## Tests

- `go test ./internal/runner` (contract). The tests set their own git config, so commit signing
  does not matter.
- The process tests run on macOS and Linux only. The sandboxed checkpoint test skips where the
  sandbox cannot run.
