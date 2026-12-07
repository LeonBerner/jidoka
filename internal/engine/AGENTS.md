# internal/engine

The loop that queues runs, hands them to runners, and watches the pull requests they open.

## Owns

- `internal/engine`: assigning runs to runners, leases and heartbeats, run completion, linked
  job triggers and `on_merge`, PR Steward and the merge of a handed-over pull request, the
  factory snapshot each run keeps, and the worker that delivers the outbox: child-job
  triggers, Jidoka's messages on issues, the `notify.webhook` post and what jobs tell their
  issue trackers.
  It owns no table: it works through the jobs store, the runs store and the factory store.

## Invariants

- The engine never sets a job's state. It turns what runners and forges report into events, and
  the jobs store applies [`jobs.Decide`](../jobs/AGENTS.md).
- A run keeps the factory and settings it was queued with. `Reload` changes only runs queued
  after it; forges and steward retries are live. `snapshot_test.go` checks this.
- The engine trusts no step about merging. `ship.NewWatch` asks `ship.Blocker` again with the
  control plane's own `github.auto_merge`. The merge goes through `guardedPull`, which checks
  the job is still shipping, and names the head commit whose checks passed.
- A notification carries job metadata and the static gate message only, never prompts, gate
  details or agent output, and it never blocks or fails a job (`notify_test.go`).
- The outbox has one worker, which only the leader runs (`outbox.go`). It claims due rows by
  moving `next_attempt_at` out by `deliveryHold` in one conditional update, so two processes
  never send a row at once. A send that succeeds marks the row delivered. One that fails
  records `attempts` and `last_error` and waits 1 s, doubling to 1 h. A permanent failure ends
  the row and keeps its error. A crash between a send and its mark sends the row again once the
  claim runs out, so a trigger is idempotent through its source key, a webhook carries the
  row's key as `Idempotency-Key`, and a comment can be posted twice at most (`crash_test.go`).
  The store's `OnChange` hook calls `Wake`, so a commit that wrote a row is delivered at once.
  A kind with no sender is not claimed, and a webhook row with no `notify.webhook` is delivered
  as a no-op.
- A `tracker` row finds its tracker by the job's source and scope (`Options.Trackers` is read at
  each delivery, so a reload applies) and makes the call the milestone names, with the row's key.
  Linear derives a comment ID from the key, so a repeat is refused and counts as sent; GitHub
  Issues and Forgejo comments take no key. The sender is registered only while a tracker is
  configured, so rows wait untouched until one is. A row whose tracker is not among them fails
  with the reason kept, and is retried with backoff. A job's tracker rows go in order: one
  waits for the earlier rows of its job, so a merge never overtakes a start that failed. What
  depends on live config, the pull request's link and the job page's URL, is read when the row
  is sent (`tracker_outbox_test.go`).
- The engine does not import `internal/controlplane` or the runner side
  (`internal/archtest/imports_test.go`).

## Tests

- `go test ./internal/engine` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
