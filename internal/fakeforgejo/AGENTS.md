# internal/fakeforgejo

A fake Forgejo server for tests. It lets the Forgejo adapter and the end-to-end tests run
without a real Forgejo.

## Owns

- `internal/fakeforgejo`: `Server`, an `httptest` server with the part of Forgejo's REST API
  that Jidoka uses. It holds repositories, pull requests, issues, labels, statuses and reviews in
  memory.

## Invariants

- **Answers.** The server answers as Forgejo does, for each endpoint that
  `internal/forge/forgejo` calls. A new call in the adapter needs an answer here that matches
  Forgejo's, because otherwise the adapter's tests prove nothing.
- **Token.** Every request must carry the server's `Token`, and the server refuses a request
  without it. The one exception is `/users/{username}`. Anyone can read it unless
  `SignInRequired` is set, and it shows only a no-reply address to a request with no token.
- **Git remote.** A local Git remote can back a repository, and the repository's `clone_url`
  names the remote. Then its pull requests read their head and base commits from what steps
  really pushed. The commits of its default branch come from the remote too. Its `contents` and `raw` routes read its files from the remote.
- **Git over HTTP.** `serveGit` serves the same remote to `git clone` and `git push`, to the bot's
  login and token alone. A test that must refuse a push therefore refuses it itself.
- **Concurrency.** Change state with `Update`, and read it with `Read`. Both are safe while
  requests run. `Answered` changes state between two requests of one read.
- **Accounts.** Each login is one account, and `UserID` is its `id` in every user that Forgejo
  shows. `AddAccount` adds a person that `/users/{username}` and `/users/search?uid=` find.
  `RenameAccount` gives the person another login and keeps their ID, as a rename on Forgejo does.

## Tests

The package has no tests of its own. These tests use it:

- `go test ./internal/forge/forgejo` (contract)
- `go test ./internal/controlplane ./internal/cli ./internal/runner` (contract)
- `go test ./internal/e2e` (e2e). It makes commits, so on a machine that signs commits, run it
  with `GIT_CONFIG_GLOBAL=/dev/null`.
