# internal/fakeforgejo

A fake Forgejo server for tests.

## Owns

- `internal/fakeforgejo`: `Server`, an `httptest` server with the part of Forgejo's REST API
  Jidoka uses, over repositories, pull requests, issues, labels, statuses and reviews held in
  memory.

## Invariants

- It answers as Forgejo does, for the endpoints `internal/forge/forgejo` calls. A new call there
  needs an answer here that matches Forgejo's, or the adapter's tests prove nothing.
- Every request must carry the server's `Token`, and one without it is refused. The one exception is
  `/users/{username}`, which anyone may read unless `SignInRequired` is set, and which shows only a
  no-reply address to a request with no token.
- A repository may be backed by a local Git remote, which its `clone_url` names. Its pull
  requests then read their head and base commits from what steps really pushed, and its
  `contents` and `raw` routes read its files.
- Change state with `Update` and read it with `Read` while requests may be running.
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
