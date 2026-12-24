# internal/fakegh

The fakegh module is a fake `gh` command for tests.

## Owns

- `internal/fakegh`: `Install`, which puts a link to the shell script `gh.sh` first on `PATH`, as `gh`.
- The setters that shape what the script answers and the failures that it returns.

## Invariants

- **One script.** Every test links to the same `gh.sh`. macOS checks each new program for about
  150 ms before the program first starts, so a script for each test made the tests slow. The script
  finds the state of its test beside the link, in `state`.
- **State in files.** The fake keeps GitHub's state in files in a temporary folder, not in
  memory. The control plane and the agent processes of one test can then share one fake.
- **Answers.** The fake answers in the shape of the real `gh`, for each command that
  `internal/forge/github` runs. A new `gh` call in the adapter needs an answer here.
- **Git remote.** Commits, comparisons, and the files and blobs that GraphQL reads come from the
  Git remote that `SetRemote` names. GitHub reads them from the repository in the same way.
- **Pull request refs.** When a call opens or merges a pull request, the fake points
  `refs/pull/<n>/head` in the remote at the pull request's branch. GitHub keeps that ref after
  someone deletes the branch, and so does the fake.
- **Bases.** A branch keeps a list of its pull requests. `AddBranchPR` and `pr create` add one
  with its base, and `pr edit --base` moves one. `pr list --base` answers only the pull requests
  into that base. A pull request with no base in the list merges into `main`.
- **Labels.** An issue keeps the labels that calls add and remove, and `Labels` reads them. The
  repository keeps the labels that calls create on it, and `RepoLabels` reads them. As GitHub
  does, the fake answers HTTP 422 to a second label with the same name. It also answers 422 to a
  color that is not six hex digits.
- **Accounts.** `SetAccount` gives GitHub an account. `users/{login}` finds it in any case, and
  `user/{id}` finds it by ID. Another login for the same ID renames the account.
- **Job logs.** Without `--allow-escape-sequences`, the fake refuses a job's log with colors, as
  `gh` does.
- **Approvals and assignees.** `SetApprovals` sets who approves every pull request. It also sets
  how many approvals the branch protection and the rulesets want. `Assignees` reads the
  assignees of a pull request. As GitHub does, the fake leaves out an account that it cannot
  assign (`RefuseAssignees`), with no error.
- **Required checks.** `SetRequiredRules` sets the checks that the branch protection and the
  rulesets require, apart from the checks that ran. As the real `gh` does, `pr checks --required`
  lists only the required checks that ran (`SetRequiredChecks`).
- **Merge queue.** `SetMergeQueue` gives the base branch a merge queue. Then `pr merge` refuses
  `--delete-branch` as `gh` does, and puts the pull request in the queue without it. An open pull
  request reads as `BLOCKED`. `MergeFromQueue` and `RemoveFromQueue` end the wait as the queue
  does.
- **No parallel tests.** `Install` uses `t.Setenv`, so a test that installs the fake cannot call
  `t.Parallel`.
- **Records.** `Calls` and `Tokens` record each command line and its `GH_TOKEN`, so a test can
  check which token a call used. `Writes` records each API call that is not a read, with its JSON
  body.
- **Pages.** A REST list answers the page that a call asks for (`page=`) from what `SetPage`
  set, or with an empty page. A reader that stops at a short page then ends. `ChangePagesAfter`
  changes a list between two page requests.
- **Page options.** With `--include`, a page has a `Link` header when the list goes on. With
  `--slurp`, the answer has every page.
- **Issue edits.** An edit of an issue answers with what `SetIssueFields` set.

## Tests

The package has no tests of its own. These tests use it:

- `go test ./internal/forge/github ./internal/forge/github/internal/ghclient` (contract)
- `go test ./internal/controlplane ./internal/cli ./internal/sources` (contract)
- `go test ./internal/e2e` (e2e). It makes commits, so on a machine that signs commits, run it
  with `GIT_CONFIG_GLOBAL=/dev/null`.
