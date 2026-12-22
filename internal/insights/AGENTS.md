# internal/insights

The insights module measures what Jidoka did. It computes the stats that Insights and Home show,
the ledger, each job's figures, the report of an eval and the comparison of evals.

## Owns

- `internal/insights`: the figures. It owns no table.

## Invariants

### Data

- **No SQL.** The module runs no SQL and never imports `internal/database`. It reads facts about
  jobs from the jobs store, facts about runs from the runs store and scores from the
  [scores store](../scores/AGENTS.md). Held by
  [`internal/archtest`](../archtest/imports_test.go).
- **Joins in Go.** It joins jobs and runs in Go, by job ID. A figure that needs a new fact gets a
  query in the store that owns the table, not here
  ([ADR 0005](../../docs/adr/0005-typed-queries-with-sqlc.md)).
- **Only readable repositories.** Insights computes every figure that a person sees from the jobs of
  the `jobs.Repos` that the caller gives it. So no figure tells of a repository that the person
  cannot read. The same holds for `Scores`. Held by
  `TestScoresComeOnlyFromTheRepositoriesTheCallerCanRead`.
- **Short reads.** `Stats` reads only the days that it shows, and the month so far for spend.

### Evals

- **Common jobs only.** `CompareEvals` counts only the jobs that every compared eval replayed.
- **One judge.** One rule, `judge`, judges each pair. An eval is better only when its lowest
  per-trial rate is above the other eval's highest rate. Otherwise the two evals tie.
- **`judge` is pure.** `judge` is a pure function with a table test, so it judges every
  comparison alike. Held by `TestAnEvalBeatsAnotherOnlyWhenItsWorstTrialBeatsTheOthersBest`.
- **Which rate.** When both evals ran held-out tests for the same jobs (`HoldoutJobs`), the rate
  is the share of eval jobs that passed their held-out tests. Otherwise the rate is the share
  that the merge gate would allow. The verdict says which rate it used (`By`).
- **Held-out tests.** An eval job's held-out tests are what the merge gate run of its first turn
  kept. Held-out tests apply to a job when any of its eval jobs ran them.
- **Every eval job counts.** When held-out tests apply to a job, every eval job of that job that
  ended counts. So an eval job that never got to run them did not pass them. Held by
  `TestHeldOutTestsCountEveryEvalJobOfAJobThatHasThem`.
- **First turns.** `Eval` counts tokens, cost, run time and the merge gate over each job's first
  turn only (`FirstTurns` of the jobs store). Its totals count each eval job that ended, and
  count each job that it replays once.

## Tests

- `go test ./internal/insights` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set)
