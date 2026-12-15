# internal/runner

A run's workspace, its steps as supervised processes, and its event log. Every runner kind
uses it.

## Owns

- `internal/runner`: preparing the workspace and private home, running each step, the event log
  (`events.jsonl`), reading the control files a step leaves, gate checkpoints, the merge
  hand-off pipe, and `RunInside`, the run a Docker or Kubernetes container or an E2B sandbox
  makes from its `request.json` (at most `MaxRequestBytes`), with `WriteResult`, which writes
  its `result.json` whole or not at all.
- `WarmStore` (`warm.go`): the warm workspaces a local or Docker runner keeps under
  `<data_directory>/warm/`, how a build clones, runs the setup through its runner kind and checks
  what it left, and the copy each run starts from.
- The host half of the exchange, which the Docker, Kubernetes and E2B connectors share: `Spool`
  (`spool.go`), the one writer of a run's `<data_directory>/runs/<id>/events.jsonl` when its steps
  run elsewhere, `TailLines` (`tail.go`), which follows a growing event log line by line, and
  `EndedState`, `MaxResultBytes`, `LimitedWriter` and `CheckTokenLasts`. Each connector keeps its own start, wait
  and stop. A process that exits, a Pod polled through `kubectl` and an RPC stream share no shape,
  so a port over them would hold each connector's whole flow. A new runner kind builds its
  `Execute` from these parts and `RunInside`.

## Invariants

- `workspaceGit` is the only way runner code runs git (`TestOnlyWorkspaceGitRunsGit`). It turns
  off hooks, filters, drivers, helpers, signing and command-running transports, and never looks
  inside submodules, because a step can write anything into `.git`.
  The runner's git sends the forge token only when it fetches a checkpoint's base, and only
  for the job's repository: `withForge` adds Jidoka's own helper (`forgeauth.GitSettings`),
  which answers for https on the repository's host and path, after every override
  (`TestResumeFetchesAnOrphanedBaseWithTheForgeToken`).
- Treat a step's control directory as hostile. `readControlBytes` opens no link, only a regular
  file, within a size limit. Read control files through it, and write and remove them through
  `writeControlFile` and `removeControlFile`, which follow no link a step left
  (`TestARestoredControlFileReplacesALinkAStepLeft`).
- With `Workspace.User` set, every step runs as that user. So do the git `workspaceGit` runs and
  the `ps` scan that finds a step's detached processes by their mark, which a root runner
  without `CAP_SYS_PTRACE` cannot read. The user owns what the runner writes for steps: the
  run's directory, which `Chown` gives away deepest first before the first step, restored
  control files, and a checkpoint's temporary index. The tests are
  `local_step_user_linux_test.go` in `internal/agentrunner`.
- `usage.json` has its own bound, `maxUsageFile` (1 MiB), because an agent's 512 tool calls
  outgrow the 64 KiB of a control file. Agents that cannot be decoded do not cost the step its
  tokens and cost (`TestAStepWithManyToolCallsKeepsItsUsage`).
- Only a step whose whole command is `jidoka merge` (`runnerv1.ParseMergeStep`) gets the hand-off
  pipe on fd 3, and it accepts exactly one `Ship` with no unknown fields. The runner opens the
  pipe for that step alone and closes it when the step ends, so no other step, and nothing an
  earlier step left running, can hand a pull request over (`handoff.go`). `$JIDOKA_DIR/bin` comes
  first on `PATH`, and the local sandbox keeps `bin/`, `agents/`, `prompts/`, `scripts/` and
  `skills/` read-only (`workspace.go`).
- A step's home is private to its run, unless the runner is unsandboxed and in login mode, where
  it is the user's own and `PrepareWorkspace` seeds nothing. For a sandboxed login run `seedHome`
  copies the logins into the private home before the first step: only `loginFiles` and the paths the runner lists, contents only. It
  refuses a symbolic link at any depth and anything that is not a regular file or directory,
  and nothing is ever copied back to the real home (`TestLoginRunLeavesTheRealHomeAndLaterRunsAlone`
  in `internal/agentrunner`). Add a harness's login file to `loginFiles` only when it is a plain
  file in the home.
- `codex exec` reads no key from its environment, so `PrepareWorkspace` logs Codex in when the
  steps get `OPENAI_API_KEY` and `codex` is on the runner's own `PATH`, never the factory's
  scripts. It pipes the key to `codex login --with-api-key` on stdin with the steps'
  environment, so the login lands in their `HOME` or `CODEX_HOME`, and never when `SharedHome`
  says the home is the user's own (`codexlogin_test.go`,
  `TestUnsandboxedLoginRunLeavesTheUsersCodexLogin`). A failed login fails the run, and its
  error holds no output, which could echo the key.
- Each step that ran has `StageResult.StartedAt`; a skipped one has none. A step's `TraceParent`
  becomes its `TRACEPARENT` in `stepOverrideEnvironment`, and a step without one gets none, even
  when the base environment has one (`TestAStepGetsItsTraceParentAndReportsWhenItStarted`). The
  Docker, Kubernetes and E2B runners run this same code inside their container or sandbox, through
  `RunInside`.
- A timeout or cancel stops the step's whole process tree: SIGTERM, then a kill after `stopGrace`.
- A checkpoint over `runnerv1.MaxPatchBytes` fails closed. It is never cut short.
- No secret leaves a run in its output or report. Each stream of a step goes through a
  `runnerv1.Masker` with the values of the forge token's variables and
  `WorkspaceOptions.SecretNames`, and `maskResult` masks the error, summary, gate details,
  what the agent wrote in its route and the held-out tests' command and output with every value a
  step got (`TestRunOutputAndTheReportHideSecrets`, `TestARouteThatIsNotValidSaysWhyAndHidesSecrets`,
  `TestHeldOutTestOutputHidesSecrets`).
- However a run ends, it reports the `route.json` its agent left (`runRoute`), read through
  `readControlBytes` and checked by `ship.ReportRoute`, or why the file is not valid. It reports
  the `holdout.json` `jidoka holdout` left the same way (`runHoldout`, `ship.ParseHoldout`), and
  nothing for one that is not valid (`TestARunReportsItsHeldOutTestsHoweverItEnds`).
- A merge gate run (`RunRequest.HeadSHA` set) saves no checkpoint, and its steps get the head
  as `JIDOKA_HEAD_SHA`. A head that is not a full commit SHA fails the run before any step. An
  eval job's merge gate run may also carry `RunRequest.ReplayPR`, which its steps get as
  `JIDOKA_REPLAY_PR`; no other run has it.
- When a run ends with a git repository in its workspace, `captureChange` reports the committed
  change since the commit the job started from: `RunRequest.BaseSHA` when set, else the merge
  base of `HEAD` and the base branch. A step gets that commit as `JIDOKA_BASE_SHA` and as
  `JIDOKA_BASE_REF`. A change git cannot measure, or one too large to list, is not reported
  (`change_test.go`).
- In a run with `RunRequest.BaseSHA`, which only an eval job's runs have, a step whose whole
  command is `jidoka agent <name>` (`agentStep`), as an `agent:` step's is, gets none of the
  forge token's variables, so its agent cannot fetch what came after the base. A step that also
  pushes or opens a pull request keeps them, as does every step of any other run, and the token
  is still masked in every step's output (`TestAnEvalJobsAgentStepRunsWithoutTheForgeToken`).
- A run never fails because of its warm workspace. A setup that fails, leaves a change git does
  not ignore, or leaves the run's token or a value of `env` in any file is discarded, and the run
  starts with an empty workspace and home and reports `cold` (`warm_test.go`). The setup gets none
  of the run's secrets.
- A ready warm workspace never changes and no step ever gets it: each run gets a copy. A build
  holds its project's lock and renames its directory into place whole, a copy holds the warm
  workspace's shared lock, and a removal moves it aside first and skips one in use. A build's
  directory stays the runner's, and what the setup left is the runner's again once it ends.
- A step or a setup can leave directories no one can write, as Go's module cache does. Remove
  what a run wrote with `RemoveAll`, which makes each directory below the path writable first and
  changes nothing outside it, never with `os.RemoveAll` (`TestARunLeavesNothingItMadeReadOnly` in
  `internal/agentrunner`).
- A spool keeps only whole JSON lines whose sequence follows the last one it kept, within
  `MaxEventLineBytes` and `MaxEventLogBytes`. The control plane refuses a gap for good, and the
  runner SDK stops at a line that is not JSON. A step can write into its own event log, so a
  connector writes a run's events only through `Spool` (`spool_test.go`,
  `TestOnlyTheNextEventReachesTheSpool` in `internal/kuberunner`).
- Imports only runner-side modules and the shared kernel (`TestImportsFollowTheDependencyRule`).
- A step that fails or times out after `checkout` saves a checkpoint, except in a merge gate run
  (`canCheckpointStep`). When the checkpoint cannot be saved, the failed step's error says the
  run cannot resume, and the run fails as it would anyway.

## Tests

- `go test ./internal/runner` (contract). It sets its own git config, so commit signing does not
  matter. The process tests run on macOS and Linux only. The sandboxed checkpoint test skips
  where the sandbox cannot run.
