# internal/engine

The loop that queues runs, hands them to runners, and watches the pull requests they open.

## Owns

- `internal/engine`: assigning runs to runners, leases and heartbeats, run completion, linked
  job triggers and `on_merge`, PR Steward and the merge of a handed-over pull request, the
  factory snapshot each run keeps, posting stored messages, and the `notify.webhook` post.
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
- A message is posted from a stored row and then marked posted. A crash between the two can
  post it twice.
- The engine does not import `internal/controlplane` or the runner side
  (`internal/archtest/imports_test.go`).

## Tests

- `go test ./internal/engine` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
