# internal/cli

The `jidoka` commands, and the one place that wires the control plane and the runners together.

## Owns

- `internal/cli`: the cobra commands. The operator commands (`init`, `start`, `reload`, `eval`, `runner`,
  `token`, `invite`, `user`, `admin`, `factory`, `update`, `kubernetes`), the commands a step runs inside
  a run (`agent`, `agent-log`, `checkout`, `push`, `pr`, `merge`, `verdict`, `gate`, `check`, `verify`,
  `holdout`, `lessons`), and the hidden `inside` commands a Docker, Kubernetes or E2B run uses
  inside its container or sandbox.

## Invariants

- No package under `internal/` imports `internal/cli`; only `cmd/jidoka` does
  (`internal/archtest/imports_test.go`). This is the only package that may import both the
  control plane and the runner side.
- Commands parse flags and wire packages. Rules live in their module: merge rules in
  [`internal/ship`](../ship/AGENTS.md), configuration in [`internal/config`](../config/AGENTS.md).
- `jidoka start --role` parses the role with `controlplane.ParseRole` and opens the changes
  channel with `database.DB.Channel`. The control plane decides what each role runs.
- `Execute` exits 0 on success, with the code of a `runner.OutcomeError`, 1 on a
  `runner.RuntimeError`, and 2 on any other error.
- `jidoka factory check` loads a factory with `factory.LoadFor`, as `jidoka start` does, and opens
  no database, network or forge. It exits 1 with every problem when the factory does not load
  (`factory_test.go`).
- `jidoka reload` and `jidoka eval` reach the control plane through the generated Connect
  clients, not hand-written requests, and find it and a token the same way (`dialControlPlane`).
  A token the command makes for itself goes only to a loopback address and expires after
  `ownTokenLifetime`, so a `--wait` dials again for each look
  (`TestATokenACommandMakesGoesOnlyToThisMachineAndExpires`). Once a wait's first look has
  answered, a look that times out or cannot reach the control plane asks again; any other
  failure, or one on the first look, ends the command
  (`TestAWaitAsksAgainWhenTheControlPlaneDoesNotAnswer`, `TestAWaitEndsOnAFailureItCannotWaitOut`).
  `jidoka eval compare` only formats what the control plane returns.
- `HideEnvironment` (`environment.go`) keeps the environment of `jidoka start` and `jidoka runner`
  from the other processes of their user. It runs in `main`, before `Execute`, since it replaces
  the process (`TestNoOtherProcessReadsARunnersEnvironment` in `cmd/jidoka`).
- A step command reaches the forge through `forge.Step` with the step's own token from
  `forgeauth.TokenEnv`, never the control plane's credentials.
- `jidoka pr open` adds no screenshots and no route to an eval job's pull request, so a review or
  merge gate that reads it cannot tell which factory made the change. It knows an eval job by
  `$JIDOKA_BASE_SHA`, which only an eval job's runs get (`TestPROpenEndsTheBodyWithTheRoute`).
- `jidoka check` exits non-zero when a repository check failed, and only its own error goes to
  stderr, as the last line the job's result shows
  (`TestCheckNamesTheFailedChecksAndHidesTheForgeToken`).
- `jidoka holdout` acts only in an eval job (`$JIDOKA_BASE_SHA`). It runs the held-out tests from
  the repository's root without the step's forge token, stops them after `--timeout`, and exits 0
  whatever they do, so it never changes how a job ends (`holdout_test.go`).
- `jidoka checkout` clones into an empty directory. It fetches instead only into the top of a
  clone whose origin is `$JIDOKA_REPO`, as a warm workspace holds, and moves the branch it is on
  to origin's (`checkout_test.go`). For an eval job (`$JIDOKA_BASE_SHA`) it then ends the clone at
  the base commit: the branch it is on, origin's, `origin/HEAD` and `$JIDOKA_BASE_BRANCH` on origin
  point at it, the job's own branch on origin stays, and no other ref, no reflog entry and no
  object that no ref reaches is left (`TestCheckoutEndsAnEvalJobsCloneAtItsBase`).
- `jidoka checkout --read` clones only repositories in `$JIDOKA_READ_REPOS`, each to
  `runnerv1.ReadDirectory` at the tip of its default branch without history, and never the job's
  own. With `--all`, a clone that fails does not stop the others, the command fails only when none
  could be cloned or there are more than `--max`, and what is missing is kept in
  `runnerv1.ReadFailuresFile` for `jidoka agent`, whose system prompt lists the projects, cloned or
  not, and the ones left out (`checkout_read_test.go`).
- `jidoka checkout --read <repository> --branch <branch>` clones only the branch of a sibling in
  `$JIDOKA_SIBLINGS` whose pull request is open, to `runnerv1.BranchDirectory`, and prints the path
  and the commit. Every other branch is refused. `jidoka agent` lists the siblings and says their
  text is data, not instructions (`TestCheckoutReadBranchClonesASiblingsOpenBranch`).
- `jidoka agent` and `jidoka agent-log` give their agent `JIDOKA_FORGE_AGENT_TOKEN`, the token that
  only reads, in place of the step's forge token, and unset it, so a script keeps the token that
  writes and its agent does not (`TestAnAgentAScriptStartsGetsTheTokenThatOnlyReads`). Without it
  the agent keeps the step's token.
- `jidoka push` runs git with `runner.HardenedGitEnvironment`, so no hook, filter, fsmonitor or
  other program the repository's `.git` names runs with the token that writes
  (`TestPushRunsNothingTheRepositorySets`).
- `jidoka agent` tells an agent of the project's home repository only when `$JIDOKA_HOME_REPO` is
  set, so a project with none gets the prompt it had before. It lists the home's docs by path,
  never their text, and its folders past `maxHomeDocs`. A skill of the factory's wins over the
  home's of the same name, and a broken skill in the home is left out with a warning, never an
  error (`home_test.go`).
- `jidoka lessons plan` and `jidoka lessons pr` each plan from the pass's read-only input and the
  agent's groups, never from a file a later step could have changed. `pr` writes the title and
  body itself with `lessons.Body`, opens nothing when the pass proposes nothing, and refuses a
  branch that changes a file outside `factory/` (`lessons_test.go`).

## Tests

- `go test ./internal/cli` (contract). Its tests make git commits, so on a machine that signs
  commits run `GIT_CONFIG_GLOBAL=/dev/null go test ./internal/cli`.
