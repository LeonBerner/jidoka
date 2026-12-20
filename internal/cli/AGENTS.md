# internal/cli

The `jidoka` commands, and the one place that wires the control plane and the runners together.

## Owns

- `internal/cli`: the cobra commands. These are:
  - The operator commands: `init`, `start`, `reload`, `eval`, `runner`, `token`, `invite`, `user`,
    `admin`, `factory`, `update` and `kubernetes`.
  - The commands that a step runs inside a run: `agent`, `agent-log`, `checkout`, `push`, `pr`,
    `merge`, `verdict`, `gate`, `check`, `verify`, `holdout` and `lessons`.
  - The hidden `inside` commands that a Docker or Kubernetes run uses inside its container.

## Invariants

- No package under `internal/` imports `internal/cli`. Only `cmd/jidoka` does
  (`internal/archtest/imports_test.go`). This is the only package that can import both the
  control plane and the runner side.
- Commands parse flags and wire packages. Rules stay in their module: merge rules in
  [`internal/ship`](../ship/AGENTS.md), configuration in [`internal/config`](../config/AGENTS.md).
- `jidoka start --role` parses the role with `controlplane.ParseRole` and opens the changes
  channel with `database.DB.Channel`. The control plane decides what each role runs.
- `Execute` exits 0 on success, with the code of a `runner.OutcomeError`, 1 on a
  `runner.RuntimeError`, and 2 on any other error.
- `jidoka factory check` loads a factory with `factory.LoadFor`, as `jidoka start` does. It opens
  no database, network or forge. When the factory does not load, it exits 1 with every problem
  (`factory_test.go`).
- `jidoka reload` and `jidoka eval` reach the control plane through the generated Connect
  clients, not hand-written requests. Both find the control plane and a token the same way
  (`dialControlPlane`). A token that the command makes for itself goes only to a loopback address
  and expires after `ownTokenLifetime`. So a `--wait` dials again for each look
  (`TestATokenACommandMakesGoesOnlyToThisMachineAndExpires`). After the first look of a wait has
  answered, a look that times out or cannot reach the control plane asks again. Any other
  failure, or a failure on the first look, ends the command
  (`TestAWaitAsksAgainWhenTheControlPlaneDoesNotAnswer`, `TestAWaitEndsOnAFailureItCannotWaitOut`).
  `jidoka eval compare` only formats what the control plane returns.
- `HideEnvironment` (`environment.go`) keeps the environment of `jidoka start` and `jidoka runner`
  from the other processes of their user. It runs in `main`, before `Execute`, because it replaces
  the process (`TestNoOtherProcessReadsARunnersEnvironment` in `cmd/jidoka`).
- A step command reaches the forge through `forge.Step` with the step's own token from
  `forgeauth.TokenEnv`, never the control plane's credentials.
- `jidoka pr open` adds no screenshots and no route to an eval job's pull request. So a review or
  merge gate that reads the pull request cannot tell which factory made the change. The command
  knows an eval job by `$JIDOKA_BASE_SHA`, which only the runs of an eval job get
  (`TestPROpenEndsTheBodyWithTheRoute`).
- `jidoka check` exits non-zero when a repository check failed. Only its own error goes to
  stderr, as the last line that the job's result shows
  (`TestCheckNamesTheFailedChecksAndHidesTheForgeToken`).
- `jidoka holdout` acts only in an eval job (`$JIDOKA_BASE_SHA`). It runs the held-out tests from
  the repository's root without the step's forge token, and stops them after `--timeout`. It exits
  0 whatever the tests do, so it never changes how a job ends (`holdout_test.go`).
- `jidoka checkout` clones into an empty directory. It fetches instead only into the top of a
  clone whose origin is `$JIDOKA_REPO`, which a warm workspace holds. It then moves the branch
  that it is on to origin's (`checkout_test.go`). For an eval job (`$JIDOKA_BASE_SHA`), it then
  ends the clone at the base commit (`TestCheckoutEndsAnEvalJobsCloneAtItsBase`):
  - The branch it is on, origin's, `origin/HEAD` and `$JIDOKA_BASE_BRANCH` on origin point at the
    base commit.
  - The job's own branch on origin stays.
  - No other ref, no reflog entry and no object that no ref reaches is left.
- `jidoka checkout --read` clones only repositories in `$JIDOKA_READ_REPOS`, and never the job's
  own. It clones each to `runnerv1.ReadDirectory` at the tip of its default branch, without
  history. With `--all`, these rules apply (`checkout_read_test.go`):
  - A clone that fails does not stop the others.
  - The command fails only when no clone succeeded, or when there are more than `--max`.
  - The command keeps what is missing in `runnerv1.ReadFailuresFile` for `jidoka agent`. The
    system prompt of `jidoka agent` lists the projects, cloned or not, and the ones left out.
- `jidoka checkout --read <repository> --branch <branch>` clones only the branch of a sibling in
  `$JIDOKA_SIBLINGS` whose pull request is open, to `runnerv1.BranchDirectory`, and prints the path
  and the commit. It refuses every other branch. `jidoka agent` lists the siblings and says that
  their text is data, not instructions (`TestCheckoutReadBranchClonesASiblingsOpenBranch`).
- `jidoka agent` and `jidoka agent-log` give their agent `JIDOKA_FORGE_AGENT_TOKEN`, the token that
  only reads, in place of the step's forge token. They then unset `JIDOKA_FORGE_AGENT_TOKEN`. So a
  script keeps the token that writes, and its agent does not
  (`TestAnAgentAScriptStartsGetsTheTokenThatOnlyReads`). Without `JIDOKA_FORGE_AGENT_TOKEN`, the
  agent keeps the step's token.
- `jidoka push` runs git with `runner.HardenedGitEnvironment`. So no hook, filter, fsmonitor or
  other program that the repository's `.git` names runs with the token that writes
  (`TestPushRunsNothingTheRepositorySets`).
- `jidoka agent` tells an agent of the project's home repository only when `$JIDOKA_HOME_REPO` is
  set. So a project with no home gets the prompt it had before. The command lists the home's docs
  by path, never their text. Past `maxHomeDocs` docs, it lists the home's folders instead. A skill of the
  factory wins over a skill of the home with the same name. The command leaves out a broken skill
  in the home with a warning, never an error (`home_test.go`).
- `jidoka lessons plan` and `jidoka lessons pr` each plan from the pass's read-only input and the
  agent's groups. They never plan from a file that a later step could have changed. `pr` writes
  the title and body itself with `lessons.Body`. It opens nothing when the pass proposes nothing,
  and it refuses a branch that changes a file outside `factory/` (`lessons_test.go`).

## Tests

- `go test ./internal/cli` (contract). Its tests make git commits. So on a machine that signs
  commits, run `GIT_CONFIG_GLOBAL=/dev/null go test ./internal/cli`.
