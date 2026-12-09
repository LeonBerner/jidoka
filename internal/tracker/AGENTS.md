# internal/tracker

The Tracker port: what the intake needs from an issue tracker, and nothing else.

## Owns

- `internal/tracker`: the `Tracker` and `LabelNames` interfaces and the `Assignment`, `Reply`
  and `IssueState` that `Tracker` passes.

## Invariants

- It imports nothing else in Jidoka, so an adapter can implement it without reaching into the
  intake ([`internal/archtest`](../archtest/imports_test.go)).
- Every write takes the key of the outbox row that makes it, the same on each attempt. An adapter
  whose tracker lets a client name a comment derives the ID from the key, so a repeat finds the
  comment and counts as sent (Linear's `commentCreate` input takes an `id`). One that does not
  ignores it, and a repeat can comment twice. Moving an issue to a state is idempotent.
- Jidoka writes to a tracker, never an agent. An agent reads issue text anyone may have
  written, so it gets no way to change the tracker.
- One issue starts one job, ever: an `Assignment.Key` is stable for its issue.
- An `Assignment.Actor` and a `Reply.Author` are the tracker's ID for the person, never a login
  or a name, which can change hands.
- Each adapter asserts that it implements the port with `var _ tracker.Tracker`.

## Tests

- No tests of its own. The adapters' tests cover it: `go test ./internal/sources` (contract)
  for Linear and GitHub Issues, and `go test ./internal/forge/forgejo` (contract) for Forgejo.
