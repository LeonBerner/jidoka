# internal/fakeforgejo

A fake Forgejo server for tests.

## Owns

- `internal/fakeforgejo`: `Server`, an `httptest` server with the part of Forgejo's REST API
  that Jidoka uses. It works on repositories, pull requests, issues, labels, statuses and reviews
  that it holds in memory.

## Invariants

- It answers as Forgejo does, for the endpoints that `internal/forge/forgejo` calls. A new call
  there needs an answer here that matches Forgejo's, or the adapter's tests prove nothing.
- Every request must carry the server's `Token`, and the server refuses a request without it. The
  one exception is `/users/{username}`. Anyone can read it unless `SignInRequired` is set, and it
  shows only a no-reply address to a request with no token.
- A local Git remote can back a repository, and the repository's `clone_url` names the remote.
  Then the repository's pull requests read their head and base commits from what steps really
  pushed, and its `contents` and `raw` routes read its files.
- Change state with `Update`, and read it with `Read`, while requests can be running.
- Each login is one account, and `UserID` is its `id` in every user Forgejo shows.
  `AddAccount` gives the server a person that `/users/{username}` and `/users/search?uid=`
  find. `RenameAccount` gives them another login and keeps their ID, as a rename on Forgejo
  does.

## Tests

It has no tests of its own. These use it:

- `go test ./internal/forge/forgejo` (contract)
- `go test ./internal/controlplane ./internal/cli ./internal/runner` (contract)
- `go test ./internal/e2e` (e2e). It makes commits, so run it with `GIT_CONFIG_GLOBAL=/dev/null`
  on a machine that signs commits.
