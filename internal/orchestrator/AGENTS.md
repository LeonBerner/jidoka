# internal/orchestrator

The Orchestrator port: how every module starts, signals and cancels a job.

## Owns

- `internal/orchestrator`: the `Orchestrator` interface (`Start`, `Signal`, `Cancel`) and the
  signals it takes: `ApproveGate`, `DenyGate`, `Rerun`, `Reply` and `Merged`.

## Invariants

- Every module outside the adapter starts, signals and cancels a job through this port, never
  through the jobs store's commands (`CreateJob`, `ApproveGate`, `DenyGate`, `Rerun`,
  `RerunFromStep`, `Reply`, `RecordMerge`, `Cancel`). `TestOnlyTheOrchestratorStartsSignalsAndCancelsJobs` in
  [`internal/archtest`](../archtest/orchestrator_test.go) type-checks every package that imports
  the jobs store and fails on a call.
- The [engine](../engine/AGENTS.md) holds the one adapter, `Durable`
  (`var _ orchestrator.Orchestrator`), which runs each job as a DBOS workflow
  ([ADR 0013](../../docs/adr/0013-durable-execution-with-dbos.md)). It records a command with the
  `Engine`'s jobs store call and then wakes the job's workflow. What the adapter learns for itself
  does not pass through the port: a run's result, a pull request's checks and merge, and a gate's
  timeout.
- It imports only the jobs lifecycle and the jobs store, for the types it passes
  ([`internal/archtest`](../archtest/imports_test.go)).

## Tests

- No tests of its own. The engine's tests cover the adapter, `go test ./internal/engine`
  (contract), the callers' tests cover the port, `go test ./internal/sources ./internal/controlplane`,
  and `internal/e2e` runs the orchestrator's scenarios end to end.
