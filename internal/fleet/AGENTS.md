# internal/fleet

The runners: each machine or cluster that asks for work, and what it last said about itself.

## Owns

- `internal/fleet`: the `runners` table, which runners are online (`Online`, within
  `OnlineWindow` of their last contact), and what a runner lacks of what a run needs (`Needs`,
  `Lacking`, in `match.go`), which the engine, the Runners page, the job page and the setup check
  all read.

## Invariants

- No other module reads or writes `runners`. Fleet reaches run data only through its `Runs`
  interface ([`internal/archtest`](../archtest/imports_test.go)).
- A runner that holds a running run, or made contact since the given time, is not removed.
  The count and the removal happen in one transaction, with the runner's row locked
  (`TestRemoveRunnerForgetsAnIdleOfflineRunner`).
- Forgetting a runner that is not there is no error. A runner that asks for work again comes
  back.
- A runner's first hello is the most it may claim (`allowed_labels`, `allowed_isolation`). A
  later hello with a label or stronger isolation the first did not have is
  `ErrBeyondFirstHello` and changes nothing, until the runner is removed or its token revoked
  or regenerated (`TestARunnerClaimsNoMoreThanItsFirstHello`).

## Tests

- `go test ./internal/fleet` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL).
  `match_test.go` checks the matching without a database.
