# internal/orchestrator

The Orchestrator port: how every module starts, signals and cancels a job.

## Owns

- `internal/orchestrator`: the `Orchestrator` interface (`Start`, `Signal`, `Cancel`).
- The signals that it takes: `ApproveGate`, `DenyGate`, `SendBackGate`, `Rerun`, `Reply`,
  `MergeSent` and `Merged`.

## Invariants

- **One way in.** Every module outside the adapter starts, signals and cancels a job through
  this port. It never calls the jobs store's commands for this, which `commands` in
  [`internal/archtest`](../archtest/orchestrator_test.go) lists.
  `TestOnlyTheOrchestratorStartsSignalsAndCancelsJobs` type-checks every package that imports
  the jobs store, and fails on a call to one of these commands.
  `TestEveryStoreCallOfTheOrchestratorIsACommand` fails when the engine's signals call a method of
  the jobs store that `commands` does not list.
- **One adapter.** The [engine](../engine/AGENTS.md) holds the one adapter, `Durable`
  (`var _ orchestrator.Orchestrator`). It runs each job as a DBOS workflow
  ([ADR 0013](../../docs/adr/0013-durable-execution-with-dbos.md)). It records a command with the
  `Engine`'s jobs store call, and then it wakes the job's workflow.
- **Not through the port.** What the adapter learns for itself does not pass through the port: a
  run's result, a pull request's checks and merge, and a gate's timeout.

## Tests

- The package has no tests of its own. The engine's tests cover the adapter:
  `go test ./internal/engine` (contract).
- The callers' tests cover the port: `go test ./internal/sources ./internal/controlplane`.
- `internal/e2e` runs the orchestrator's scenarios end to end.
