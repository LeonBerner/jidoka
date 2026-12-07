# internal/engine

The loop that queues runs, hands them to runners, and watches the pull requests they open.

## Owns

- `internal/engine`: the built-in [Orchestrator](../orchestrator/AGENTS.md) (`orchestrator.go`),
  assigning runs to runners, leases and heartbeats, run completion, linked
  job triggers and `on_merge`, PR Steward and the merge of a handed-over pull request, the
  factory snapshot each run keeps, an eval's candidate snapshot, and the worker that delivers the outbox: child-job
  triggers, Jidoka's messages on issues, the `notify.webhook` post and what jobs tell their
  issue trackers.
  It owns no table: it works through the jobs store, the runs store and the factory store.

## Invariants

- The engine never sets a job's state. It turns what runners and forges report into events, and
  the jobs store applies [`jobs.Decide`](../jobs/AGENTS.md).
- A run keeps the factory and settings it was queued with. `Reload` changes only runs queued
  after it; forges and steward retries are live. `snapshot_test.go` checks this.
- An eval job's runs are queued with the candidate snapshot the job keeps, never the current
  factory; an eval run whose candidate cannot be read is refused. It starts from its base
  commit (`RunRequest.BaseSHA`). A candidate (`Candidate`) has auto-merge off. `jobs.Decide` never lets an eval job
  wait on its checks, so the engine never merges its pull request and PR Steward never runs it
  (`eval_test.go`).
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
  Each tick or wake starts one pass for every kind that has none running, so a target that is
  slow or unreachable holds up its own kind and no other past the next tick
  (`TestAStuckCollectorDoesNotDelayAMessage`). A pass claims another page only when every row
  of the last page was delivered or dropped, so an unreachable target is asked once for each row
  of one page, and again at the next tick (`TestAKindStopsClaimingAfterATransientFailure`).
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
- A `trace` row sends spans of a traced job to the OTLP collector (`traces.go`, [ADR
  0011](../../docs/adr/0011-job-traces-from-the-outbox.md)). Its sender is registered only while
  `Options.Traces` is set, so rows wait untouched until then, and a job made while tracing was
  on keeps its trace after it is turned off. The row says which run's subtree, or the job's own
  span with the state and time of the move. The sender reads the job from the jobs store and the
  run and its stages from the runs store when it sends, builds the spans with `internal/traces`
  and exports them, so a repeated send has the same span IDs. A row whose job or run is gone, or
  whose trace ID is unreadable, or that the exporter says is permanent (`traces.ErrPermanent`, such
  as a collector's 400), ends with its error kept (`TestASpanExportThatIsPermanentEndsTheRow`).
  Any other export failure is retried with the outbox's backoff. A run that is cancelled never moves its job, so only the job's own span
  is sent for it. `Assign` gives each step of a traced job's run its span's `traceparent`
  (`Step.TraceParent`), named by the step's position, the same position the runs store keeps
  (`traces_test.go`).
- The engine does not import `internal/controlplane` or the runner side
  (`internal/archtest/imports_test.go`).

## Tests

- `go test ./internal/engine` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
