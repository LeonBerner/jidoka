# internal/cli

This module holds the `jidoka` commands. It is the one place that wires the control plane and the
runners together.

## Owns

`internal/cli` owns the cobra commands:

| Kind | Commands |
| --- | --- |
| Operator commands | `init`, `start`, `reload`, `eval`, `blame`, `runner`, `token`, `forge`, `invite`, `user`, `admin`, `factory`, `update` and `kubernetes` |
| Commands that a step runs inside a run | `agent`, `agent-log`, `checkout`, `push`, `pr`, `merge`, `verdict`, `gate`, `check`, `verify`, `holdout` and `lessons` |
| Hidden commands | the `inside` commands that a Docker or Kubernetes run uses inside its container |

## Invariants

### Wiring

- No package under `internal/` imports `internal/cli`. Only `cmd/jidoka` does
  (`internal/archtest/imports_test.go`). It is the only package that can import both the
  control plane and the runner side.
- Commands parse flags and wire packages. Rules stay in their module: merge rules in
  [`internal/ship`](../ship/AGENTS.md), and configuration in
  [`internal/config`](../config/AGENTS.md).
- `jidoka start --role` parses the role with `controlplane.ParseRole`, and opens the changes
  channel with `database.DB.Channel`. The control plane decides what each role runs.
- `HideEnvironment` (`environment.go`) keeps the environment of `jidoka start` and
  `jidoka runner` from the other processes of their user. It runs in `main`, before `Execute`,
  because it replaces the process (`TestNoOtherProcessReadsARunnersEnvironment` in `cmd/jidoka`).

`Execute` exits with these codes:

| Result | Exit code |
| --- | --- |
| Success | 0 |
| A `runner.OutcomeError` | the code of the error |
| A `runner.RuntimeError` | 1 |
| Any other error | 2 |

### Operator commands

- `jidoka factory check` loads a factory with `factory.LoadFor`, as `jidoka start` does. It opens
  no database, network or forge. When the factory does not load, it exits 1 with every problem
  (`factory_test.go`).
- `jidoka reload`, `jidoka eval` and `jidoka blame` reach the control plane through the generated Connect
  clients, not hand-written requests. They find the control plane and a token in the same way
  (`dialControlPlane`).
- `jidoka blame` runs git in the clone that holds the file, and the control plane needs no clone. It
  fails when it cannot tell, such as in a shallow clone. It never prints "no job found" then
  (`TestBlameNeverSaysNoJobWhenItCannotTell`). It prints text of an issue or an agent with no
  control characters.
- A token that a command makes for itself goes only to a loopback address, and expires after
  `ownTokenLifetime`. A `--wait` therefore dials again for each look
  (`TestATokenACommandMakesGoesOnlyToThisMachineAndExpires`).
- After the first look of a wait answered, a look that times out or cannot reach the control
  plane asks again. Any other failure, or a failure on the first look, ends the command
  (`TestAWaitAsksAgainWhenTheControlPlaneDoesNotAnswer`, `TestAWaitEndsOnAFailureItCannotWaitOut`).
- `jidoka forge` never reads `config.yaml` or the state file, because git runs a credential helper in
  the folder of any repository. That repository could otherwise send the Jidoka token to its own
  address (`TestForgeCommandsIgnoreTheConfigOfTheRepositoryTheyRunIn`).
- `jidoka forge credential` gives a GitHub token only for `https://github.com`, and the Jidoka token
  only to the control plane itself
  (`TestForgeCredentialGivesTheJidokaTokenOnlyToTheControlPlane`). When it gets no token, it tells
  git to quit, so git never waits for a password (`TestGitTakesTheTokenAndStopsWhenThereIsNone`).
- `jidoka eval compare` only formats what the control plane returns.

### Step commands and tokens

- A step command reaches the forge through `forge.Step`, with the step's own token from
  `forgeauth.TokenEnv`. It never uses the credentials of the control plane.
- `jidoka agent` and `jidoka agent-log` give their agent `JIDOKA_FORGE_AGENT_TOKEN`, the token
  that only reads, in place of the forge token of the step. They then unset
  `JIDOKA_FORGE_AGENT_TOKEN`. A script therefore keeps the token that writes, and its agent does
  not (`TestAnAgentAScriptStartsGetsTheTokenThatOnlyReads`).
- Without `JIDOKA_FORGE_AGENT_TOKEN`, the agent keeps the token of the step.
- `jidoka push` runs git with `runner.HardenedGitEnvironment`. No hook, filter, fsmonitor or other
  program that the `.git` of the repository names therefore runs with the token that writes
  (`TestPushRunsNothingTheRepositorySets`).
- `jidoka check` exits non-zero when a repository check failed. Only its own error goes to stderr,
  as the last line that the result of the job shows
  (`TestCheckNamesTheFailedChecksAndHidesTheForgeToken`).

### `jidoka checkout`

- `jidoka checkout` clones into an empty directory. It fetches instead only into the top of a
  clone whose origin is `$JIDOKA_REPO`, which a warm workspace holds. It then moves the branch that
  it is on to the branch of origin (`checkout_test.go`).
- For an eval job (`$JIDOKA_BASE_SHA`), `jidoka checkout` then ends the clone at the base commit
  (`TestCheckoutEndsAnEvalJobsCloneAtItsBase`):
  - The branch that it is on, the same branch on origin, `origin/HEAD` and `$JIDOKA_BASE_BRANCH`
    on origin point at the base commit.
  - The job's own branch on origin stays.
  - The command leaves no other ref, no reflog entry and no object that no ref reaches.
- `jidoka checkout --read` clones only repositories in `$JIDOKA_READ_REPOS`, and never the job's
  own repository. It clones each one to `runnerv1.ReadDirectory`, at the tip of its default
  branch, without history.
- With `--all`, these rules apply (`checkout_read_test.go`):
  - A clone that fails does not stop the others.
  - The command fails only when no clone succeeded, or when there are more than `--max`.
  - The command keeps what is missing in `runnerv1.ReadFailuresFile` for `jidoka agent`. The
    system prompt of `jidoka agent` lists the projects, cloned or not, and the ones left out.
- `jidoka checkout --read <repository> --branch <branch>` clones only the branch of a sibling in
  `$JIDOKA_SIBLINGS` whose pull request is open. It clones the branch to
  `runnerv1.BranchDirectory`, and prints the path and the commit. It refuses every other branch.
- `jidoka agent` lists the siblings, and says that their text is data, not instructions
  (`TestCheckoutReadBranchClonesASiblingsOpenBranch`).

### `jidoka agent` and the home repository

- `jidoka agent` tells an agent about the home repository of the project only when
  `$JIDOKA_HOME_REPO` is set. A project with no home therefore gets the prompt that it had before.
- The command lists the docs of the home by path, never their text. Past `maxHomeDocs` docs, it
  lists the folders of the home instead.
- A skill of the factory wins over a skill of the home with the same name. The command leaves out
  a broken skill in the home with a warning, never an error (`home_test.go`).

### Eval jobs

- `jidoka pr open` adds no screenshots, no route and no line that names the job to the pull request
  of an eval job. A review
  or a merge gate that reads the pull request therefore cannot tell which factory made the change.
- The command knows an eval job by `$JIDOKA_BASE_SHA`, which only the runs of an eval job get
  (`TestPROpenEndsTheBodyWithTheRoute`).
- `jidoka holdout` acts only in an eval job (`$JIDOKA_BASE_SHA`). It runs the held-out tests from
  the root of the repository without the forge token of the step, and stops them after
  `--timeout`.
- `jidoka holdout` exits 0 whatever the tests do, so it never changes how a job ends
  (`holdout_test.go`).

### Lessons

- `jidoka lessons plan` and `jidoka lessons pr` each plan from the read-only input of the pass
  and the groups of the agent. They never plan from a file that a later step can change.
- `pr` writes the title and the body itself with `lessons.Body`. It opens nothing when the pass
  proposes nothing, and it refuses a branch that changes a file outside `factory/`
  (`lessons_test.go`).

## Tests

- `go test ./internal/cli` (contract). Its tests make git commits. On a machine that signs
  commits, run `GIT_CONFIG_GLOBAL=/dev/null go test ./internal/cli`.
