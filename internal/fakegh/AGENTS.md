# internal/fakegh

A fake `gh` command for tests.

## Owns

- `internal/fakegh`: `Install`, which writes a shell script named `gh` first on `PATH`, and the
  setters that shape what it answers and the failures it returns.

## Invariants

- GitHub's state lives in files in a temporary folder, not in memory, so the control plane and
  agent processes in one test share one fake.
- It answers in the shape the real `gh` does, for the commands `internal/forge/github` runs. A
  new `gh` call there needs an answer here.
- Commits, comparisons and the files and blobs GraphQL reads come from the Git remote
  `SetRemote` names, as they would from the repository on GitHub. Opening or merging a pull
  request points `refs/pull/<n>/head` there at its branch, which GitHub keeps after the branch is
  deleted.
- An issue keeps the labels put on it and taken off, which `Labels` reads, and the repository
  the labels created on it, which `RepoLabels` reads. As on GitHub, a second label with a name
  and a color that is not six hex digits are refused with HTTP 422.
- `SetAccount` gives GitHub an account, which `users/{login}` finds in any case and
  `user/{id}` finds by ID. Setting another login for the same ID renames it.
- A job's log with colors is refused without `--allow-escape-sequences`, as `gh` does.
- `SetApprovals` sets who approves every pull request and how many approvals the branch protection
  and the rulesets want. `Assignees` reads who a pull request is assigned to. As on GitHub, an
  account that cannot be assigned (`RefuseAssignees`) is left out with no error.
- `Install` uses `t.Setenv`, so a test that installs it cannot call `t.Parallel`.
- `Calls` and `Tokens` record each command line and its `GH_TOKEN`, so a test can check which
  token a call used. `Writes` records each API call that is not a read with its JSON body.
- A REST list answers the page a call asks for (`page=`) from what `SetPage` set, or an empty
  page, so a reader that stops at a short page ends. An edit of an issue answers with what
  `SetIssueFields` set.

## Tests

It has no tests of its own. These use it:

- `go test ./internal/forge/github ./internal/forge/github/internal/ghclient` (contract)
- `go test ./internal/controlplane ./internal/cli ./internal/sources` (contract)
- `go test ./internal/e2e` (e2e). It makes commits, so run it with `GIT_CONFIG_GLOBAL=/dev/null`
  on a machine that signs commits.
