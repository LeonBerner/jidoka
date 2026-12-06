# internal/sources

The intake: every way a job starts.

## Owns

- `internal/sources`: `Intake` (the web app, the run API, MCP and linked triggers), `Schedule`
  (automations on cron), `Poller` and `TrackerRules` (trackers), and the Linear and GitHub
  Issues trackers. It owns no table: jobs, source cursors and tracker reports live in the
  [jobs store](../jobs/AGENTS.md).

## Invariants

- Only this module creates jobs. Every path ends in `jobs/store.CreateJob`, so a new way to
  start work goes through `Intake`, not around it.
- Every request has a source key, and a repeated key returns the job it first made, so a
  retry starts nothing new. `intake_test.go` checks it.
- A tracker adapter implements the `tracker.Tracker` port in [`internal/tracker`](../tracker),
  which imports nothing from here.
- `Poller` moves its cursor past a timestamp only once every assignment at it is handled, so a
  cap, an error or a restart neither misses nor repeats one. An assignment starts a job only
  when its actor is in `allowed_users`.
- This module does not import `internal/controlplane` or the runner side
  (`internal/archtest/imports_test.go`).

## Tests

- `go test ./internal/sources` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
