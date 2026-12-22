# internal/tracker

The tracker module is the Tracker port: what the intake needs from an issue tracker, and nothing
else.

## Owns

- `internal/tracker`: the `Tracker` and `LabelNames` interfaces, and the `Assignment`, `Reply`
  and `IssueState` that `Tracker` passes.
- `internal/tracker/trackertest`: the checks of the port that every adapter runs on itself.

## Invariants

### The port

- **No imports.** The port imports nothing else in Jidoka, so an adapter can implement it without
  reaching into the intake. Held by [`internal/archtest`](../archtest/imports_test.go).
- **Each adapter asserts it.** Each adapter asserts that it implements the port with
  `var _ tracker.Tracker`, so a change to the port fails at compile time.

### Reads

- **Oldest first, and never a split.** `Assignments` returns the issues updated after `since`,
  oldest first. When an adapter cannot read all of them, it returns the oldest ones. It does
  not split a group of issues that have the same `UpdatedAt`. So the poller moves its cursor only
  past issues that it read, and the next poll reads the rest.
- **One function for the rule.** `Oldest` applies the rule to a read that stopped early. Held by
  `trackertest.ReadsEveryAssignmentOnce`, which each adapter runs.
- **No error that stays.** A read that stops early is not an error, because the same error
  would come back on every poll and no job would start again. An adapter fails only when no later
  poll can lose an issue otherwise: every issue that it read has one `UpdatedAt`
  (`ErrCutInOneTime`).
- **Replies, whole or not at all.** `Replies` returns every reply in its span or fails with
  `ErrTooManyReplies`. The poller then asks for a shorter span.

### Writes

- **The outbox key.** Every write takes the key of the outbox row that makes it, the same on each
  attempt.
- **Named comments.** Some trackers let a client name a comment. Linear's `commentCreate` input
  takes an `id`. An adapter for such a tracker derives the ID from the key, so a repeat finds the
  comment and counts as sent.
- **Other trackers.** Another adapter ignores the key, and a repeat can comment twice. Moving an
  issue to a state is idempotent.
- **Best effort writes.** A claim on an issue (an assignee) is best effort, and so is a status
  beyond what the tracker needs to keep the issue Jidoka's. If a tracker does not take them, Jidoka
  logs it, and it is never an error. So they never hold a milestone back.
- **Check the answer.** Each write checks the tracker's answer, because GitHub ignores an
  assignee or a status that it cannot take, without an error.
- **Agents never write.** Jidoka writes to a tracker, never an agent. An agent reads issue text
  that anyone can write, so it gets no way to change the tracker.

### Identity

- **One issue, one job.** One issue starts one job, ever, because an `Assignment.Key` is stable
  for its issue.
- **IDs, not names.** An `Assignment.Actor` and a `Reply.Author` are the tracker's ID for the
  person. They are never a login or a name, which can change hands.

### The web app

- **Source names.** A tracker's `Name()` is the source of the jobs that it starts. So the
  jobs show in the jobs list and its filter with no change outside the adapter.
- **Icon and label.** The tracker's icon and label are a line each in the web app
  (`source-mark.tsx` and `sourceLabels` in `jobs.ts`). Until someone adds those lines, the
  tracker shows a generic icon.

## Tests

The port has no tests of its own. The adapters' tests cover it:

| Command | Tier | Covers |
| --- | --- | --- |
| `go test ./internal/sources` | contract | Linear |
| `go test ./internal/forge/labeltracker` | unit | the label tracker of GitHub's and Forgejo's issues |
| `go test ./internal/forge/github ./internal/forge/forgejo` | contract | their hosts |
