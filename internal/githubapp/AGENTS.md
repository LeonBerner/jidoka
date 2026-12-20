# internal/githubapp

Short-lived GitHub tokens for one repository, and the bot identity, from a GitHub App.

## Owns

- `internal/githubapp`: `App`, which signs the app's JWT, finds the installation for a
  repository, mints installation tokens and looks up the app's bot account.

## Invariants

- A token reaches one repository with `Permissions` and nothing more: no workflows, settings or
  secrets. If you widen `Permissions`, you widen what every run can do
  (`TestTokenIsScopedToTheRunsRepository`). A token for another repository that a run can read
  has `ReadCode` instead (`TestATokenToReadCodeReadsContentsAlone`). `ReadToken` is the one token
  that reaches more than one repository. It has `ReadCode` on repositories of one owner, so a run
  that reads many of them needs one token (`TestOneTokenReadsManyRepositoriesOfAnOwner`).
- `Token` mints a new token on every call, so a run gets the whole hour. Only the control
  plane's own short calls use `CachedToken`, which reuses a token while it has more than ten
  minutes left.
- A repository is `owner/name` on github.com. `App` refuses a repository that
  `forge.ParseGitHubRepo` rejects, before any request.
- A 404 or 422 to a token request makes `App` forget the cached installation, so `App` notices a
  removed app. `Installed` always asks GitHub.

## Tests

- `go test ./internal/githubapp` (contract, against an `httptest` server)
