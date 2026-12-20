# internal/insights

Measures what Jidoka did: the stats Insights and Home show, the ledger, each job's figures, the report
of an eval and the comparison of evals.

## Owns

- `internal/insights`: the figures. It owns no table.

## Invariants

- It runs no SQL and never imports `internal/database`. It reads facts about jobs from the
  jobs store and facts about runs from the runs store
  ([`internal/archtest`](../archtest/imports_test.go)).
- It joins jobs and runs in Go, by job ID. A figure that needs a new fact gets a query in the
  store that owns the table, not here
  ([ADR 0005](../../docs/adr/0005-typed-queries-with-sqlc.md)).
- Insights computes every figure that a person sees from the jobs of the `jobs.Repos` that the
  caller gives it. So no figure tells of a repository that the person cannot read.
- `Stats` reads only the days it shows, and the month so far for spend.
- `CompareEvals` counts only the jobs that every compared eval replayed. One rule, `judge`,
  judges each pair. An eval is better only when its lowest per-trial rate is above the other
  eval's highest rate. Otherwise the two evals tie.
- When both evals ran held-out tests for the same jobs (`HoldoutJobs`), the rate is the share of
  eval jobs that passed their held-out tests. Otherwise the rate is the share that the merge gate
  would allow. The verdict says which rate it used (`By`).
- `judge` is a pure function with a table test
  (`TestAnEvalBeatsAnotherOnlyWhenItsWorstTrialBeatsTheOthersBest`), so it judges every comparison
  alike.
- An eval job's held-out tests are what the merge gate run of its first turn kept. A job has
  held-out tests when any of its eval jobs ran them. Then every eval job of that job that ended
  counts, so an eval job that never got to run them did not pass them
  (`TestHeldOutTestsCountEveryEvalJobOfAJobThatHasThem`).
- `Eval` counts tokens, cost, run time and the merge gate over each job's first turn only
  (`FirstTurns` of the jobs store). Its totals count each eval job that ended, and count each job
  that it replays once.

## Tests

- `go test ./internal/insights` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set)
