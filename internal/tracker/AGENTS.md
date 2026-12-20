# internal/tracker

The Tracker port: what the intake needs from an issue tracker, and nothing else.

## Owns

- `internal/tracker`: the `Tracker` and `LabelNames` interfaces and the `Assignment`, `Reply`
  and `IssueState` that `Tracker` passes.

## Invariants

- It imports nothing else in Jidoka, so an adapter can implement it without reaching into the
  intake ([`internal/archtest`](../archtest/imports_test.go)).
- Every write takes the key of the outbox row that makes it, the same on each attempt. Some
  trackers let a client name a comment (Linear's `commentCreate` input takes an `id`). An adapter
  for such a tracker derives the ID from the key, so a repeat finds the comment and counts as
  sent. Another adapter ignores the key, and a repeat can comment twice. Moving an issue to a
  state is idempotent.
- Some writes are best effort: a claim on an issue (an assignee), and a status beyond what the
  tracker needs to keep the issue Jidoka's. If a tracker does not take them, Jidoka logs it, and
  it is never an error. So they never hold a milestone back. Each write checks the tracker's
  answer, because GitHub ignores an assignee or a status that it cannot take, without an error.
- Jidoka writes to a tracker, never an agent. An agent reads issue text that anyone can have
  written, so it gets no way to change the tracker.
- One issue starts one job, ever: an `Assignment.Key` is stable for its issue.
- An `Assignment.Actor` and a `Reply.Author` are the tracker's ID for the person, never a login
  or a name, which can change hands.
- Each adapter asserts that it implements the port with `var _ tracker.Tracker`.
- A tracker's `Name()` is the source of the jobs that it starts. So the jobs show in the jobs list
  and its filter with no change outside the adapter. The tracker's icon and label are a line each
  in the web app (`source-mark.tsx` and `sourceLabels` in `jobs.ts`). Until someone adds those
  lines, the tracker shows a generic icon.

## Tests

- No tests of its own. The adapters' tests cover it: `go test ./internal/sources` (contract)
  for Linear, `go test ./internal/forge/labeltracker` (unit) for the label tracker of GitHub's
  and Forgejo's issues, and `go test ./internal/forge/github ./internal/forge/forgejo`
  (contract) for their hosts.
