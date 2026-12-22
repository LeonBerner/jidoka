# internal/scores

The scores module keeps how good merged changes are. A scorer job reads the merged change of
another job, the scored job, and gives it a score from 1 to 5.

## Owns

- `internal/scores/store`: the `scores` table, with one row for each scorer job. A row has the
  scored job, the scorer job, the repository, the pipeline of the scored job, and the model of the
  scorer. It also has the score, the summary and the time.

The [runner protocol](../../api/AGENTS.md) owns `score.json` and its rules. The
[engine](../engine/AGENTS.md) decides which scores to keep, and
[Insights](../insights/AGENTS.md) reads them for the API.

## Invariants

- **Apart from the scored job.** A score never changes the job that it is about. The store writes
  no event and never reads or writes the tables of the jobs store. Held by `internal/archtest` and
  `TestAScoreIsKeptAndLeavesTheScoredJobAsItWas` in `internal/engine`.
- **One score for each scorer job.** A second score from the same scorer job replaces the first.
  So a completion that comes twice, or a retry of the scorer job, never counts a change twice.
  Held by `TestASecondScoreFromOneScorerJobReplacesTheFirst`.
- **The caller names the repositories.** `List` returns only the scores of the repositories that
  its filter names, unless the filter says every repository. Held by
  `TestListFiltersByRepositoryPipelineAndTime`.
- **An unknown model.** The model is empty when the agent definition leaves it to the harness. The
  store keeps such a score.

## Tests

- `go test ./internal/scores/store` (contract, on SQLite, or on PostgreSQL when
  `TEST_POSTGRES_URL` is set).
