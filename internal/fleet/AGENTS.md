# internal/fleet

The runners: each machine or cluster that asks for work, and what it last said about itself.
The engine and the web app read the fleet to match runs to runners.

## Owns

- `internal/fleet`: the `runners` table, and which runners are online (`Online`). A runner is
  online within `OnlineWindow` of its last contact.
- What a runner lacks of what a run needs (`Needs`, `Lacking`, in `match.go`). The engine, the
  Runners page, the job page and the setup check all read it.

## Invariants

- **One owner.** No other module reads or writes `runners`. Fleet reaches run data only through
  its `Runs` interface. This keeps the table's rules in one place, and
  [`internal/archtest`](../archtest/imports_test.go) holds the import rule.
- **Safe removal.** Fleet does not remove a runner that holds a running run, or that made
  contact since the given time. The count and the removal happen in one transaction that locks
  the runner's row, so a runner cannot claim a run between them
  (`TestRemoveRunnerForgetsAnIdleOfflineRunner`).
- **Forget is idempotent.** To forget a runner that is not there is no error. A runner that asks
  for work again comes back.
- **First hello.** A runner's first hello is the most that it can claim (`allowed_labels`,
  `allowed_isolation`). A later hello can carry a label or a stronger isolation that the first
  hello did not have. That hello gets `ErrBeyondFirstHello` and changes nothing, so a runner
  cannot raise its own access. This holds until someone removes the runner, or revokes or
  regenerates its token (`TestARunnerClaimsNoMoreThanItsFirstHello`).

## Tests

- `go test ./internal/fleet` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL`
  set). `match_test.go` checks the matching without a database.
