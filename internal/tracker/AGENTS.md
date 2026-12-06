# internal/tracker

The Tracker port: what the intake needs from an issue tracker, and nothing else.

## Owns

- `internal/tracker`: the `Tracker` interface and the `Assignment`, `Reply` and `IssueState`
  it passes.

## Invariants

- It imports nothing else in Jidoka, so an adapter can implement it without reaching into the
  intake ([`internal/archtest`](../archtest/imports_test.go)).
- Jidoka writes to a tracker, never an agent. An agent reads issue text anyone may have
  written, so it gets no way to change the tracker.
- One issue starts one job, ever: an `Assignment.Key` is stable for its issue.
- Each adapter asserts that it implements the port with `var _ tracker.Tracker`.

## Tests

- No tests of its own. The adapters' tests cover it: `go test ./internal/sources` (contract)
  for Linear and GitHub Issues, and `go test ./internal/forge/forgejo` (contract) for Forgejo.
