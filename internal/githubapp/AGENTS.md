# internal/githubapp

Short-lived GitHub tokens for one repository, and the bot identity, from a GitHub App.

## Owns

- `internal/githubapp`: `App`, which signs the app's JWT and finds the installation for a
  repository. It also mints installation tokens and looks up the app's bot account. `Load` reads the
  app's private key from a `KeySource`: a file, or a command that prints it.

## Invariants

- **Narrow tokens.** A token reaches one repository with `Permissions` and nothing more: no
  workflows, settings or secrets. If you widen `Permissions`, you widen what every run can do
  (`TestTokenIsScopedToTheRunsRepository`).
- **Read tokens.** A token for another repository that a run can read has `ReadCode` instead
  (`TestATokenToReadCodeReadsContentsAlone`). `ReadToken` is the one token that reaches more than
  one repository. It has `ReadCode` on repositories of one owner, so a run that reads many of
  them needs only one token (`TestOneTokenReadsManyRepositoriesOfAnOwner`).
- **Fresh tokens for runs.** `Token` mints a new token on every call, so a run gets the whole
  hour. Only the control plane's own short calls use `CachedToken`. It reuses a token while the
  token has more than ten minutes left.
- **One read of the key.** `Load` reads its source one time, and returns the hash of the bytes that
  it read. A reload compares the hashes, so it runs a key command only one time
  (`TestLoadRunsTheKeyCommandOnceInItsDirectory`).
- **A key command stays quiet.** An error names the program and its exit status, never its arguments
  or what it printed. The error reaches the log and the person who reloads
  (`TestLoadSaysWhyAKeyCommandFailedButNotWhatItPrinted`).
- **Valid repositories.** A repository is `owner/name` on github.com. `App` refuses a repository
  that `forge.ParseGitHubRepo` rejects, before it sends any request.
- **Removed apps.** A 404 or 422 to a token request makes `App` forget the cached installation,
  so `App` notices a removed app. `Installed` always asks GitHub.

## Tests

- `go test ./internal/githubapp` (contract, against an `httptest` server)
