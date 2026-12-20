# internal/fakegh

A fake `gh` command for tests.

## Owns

- `internal/fakegh`: `Install`, which writes a shell script named `gh` first on `PATH`. Also the
  setters that shape what the script answers and the failures it returns.

## Invariants

- The fake keeps GitHub's state in files in a temporary folder, not in memory. So the control
  plane and the agent processes in one test share one fake.
- It answers in the shape the real `gh` does, for the commands `internal/forge/github` runs. A
  new `gh` call there needs an answer here.
- Commits, comparisons and the files and blobs that GraphQL reads come from the Git remote that
  `SetRemote` names, as they would from the repository on GitHub. When a call opens or merges a
  pull request, the fake points `refs/pull/<n>/head` in that remote at the pull request's branch.
  GitHub keeps that ref after someone deletes the branch.
- An issue keeps the labels that calls add and remove, which `Labels` reads. The repository keeps
  the labels that calls create on it, which `RepoLabels` reads. As on GitHub, the fake answers HTTP 422
  to a second label with the same name, and to a color that is not six hex digits.
- `SetAccount` gives GitHub an account, which `users/{login}` finds in any case and
  `user/{id}` finds by ID. Another login for the same ID renames the account.
- Without `--allow-escape-sequences`, the fake refuses a job's log with colors, as `gh` does.
- `SetApprovals` sets who approves every pull request. It also sets how many approvals the branch
  protection and the rulesets want. `Assignees` reads the assignees of a pull request. As on
  GitHub, the fake leaves out an account that it cannot assign (`RefuseAssignees`), with no error.
- `Install` uses `t.Setenv`, so a test that installs it cannot call `t.Parallel`.
- `Calls` and `Tokens` record each command line and its `GH_TOKEN`, so a test can check which
  token a call used. `Writes` records each API call that is not a read with its JSON body.
- A REST list answers the page that a call asks for (`page=`) from what `SetPage` set, or with an
  empty page. So a reader that stops at a short page ends. An edit of an issue answers with what
  `SetIssueFields` set.

## Tests

It has no tests of its own. These use it:

- `go test ./internal/forge/github ./internal/forge/github/internal/ghclient` (contract)
- `go test ./internal/controlplane ./internal/cli ./internal/sources` (contract)
- `go test ./internal/e2e` (e2e). It makes commits, so run it with `GIT_CONFIG_GLOBAL=/dev/null`
  on a machine that signs commits.
