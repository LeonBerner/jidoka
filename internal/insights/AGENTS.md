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
- Every figure a person sees is computed from the jobs of the `jobs.Repos` it is given, so none tells of
  a repository they may not read.
- `Stats` reads only the days it shows, and the month so far for spend.
- `CompareEvals` counts only the jobs every eval it compares replayed. One rule judges each pair,
  `judge`: an eval is better only when its lowest per-trial rate is above the other's highest, and
  otherwise they tie. The rate is the share of eval jobs that passed their held-out tests when
  both evals ran held-out tests for the same jobs (`HoldoutJobs`), and else the share the merge
  gate would allow, and the verdict says which (`By`). It is a pure function with a table test
  (`TestAnEvalBeatsAnotherOnlyWhenItsWorstTrialBeatsTheOthersBest`), so every comparison is judged
  alike.
- An eval job's held-out tests are what its first turn's merge gate run kept. A job has held-out
  tests when any eval job of it ran them, and then every eval job of it that ended counts, so one
  that never got to run them did not pass them (`TestHeldOutTestsCountEveryEvalJobOfAJobThatHasThem`).
- `Eval` counts tokens, cost, run time and the merge gate over each job's first turn only
  (`FirstTurns` of the jobs store). Its totals count each eval job that ended and, once, each job it
  replays.

## Tests

- `go test ./internal/insights` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
