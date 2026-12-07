# internal/orchestrator

The Orchestrator port: how every module starts, signals and cancels a job.

## Owns

- `internal/orchestrator`: the `Orchestrator` interface (`Start`, `Signal`, `Cancel`) and the
  signals it takes: `ApproveGate`, `DenyGate`, `Rerun` and `Reply`.

## Invariants

- Every module outside the adapter starts, signals and cancels a job through this port, never
  through the jobs store's commands (`CreateJob`, `ApproveGate`, `DenyGate`, `Rerun`,
  `RerunFromStep`, `Reply`, `Cancel`). `TestOnlyTheOrchestratorStartsSignalsAndCancelsJobs` in
  [`internal/archtest`](../archtest/orchestrator_test.go) type-checks every package that imports
  the jobs store and fails on a call.
- The [engine](../engine/AGENTS.md) holds both adapters (`var _ orchestrator.Orchestrator`): the
  built-in `Engine`, and `Durable`, which runs each job as a DBOS workflow
  ([ADR 0013](../../docs/adr/0013-durable-execution-with-dbos.md)). `server.orchestrator` picks one;
  `builtin` is the default. Both record a command with the same jobs store call. What an adapter
  learns for itself does not pass through the port: a run's result, a pull request's checks and
  merge, and a gate's timeout.
- It imports only the jobs lifecycle and the jobs store, for the types it passes
  ([`internal/archtest`](../archtest/imports_test.go)).

## Tests

- No tests of its own. The engine's tests cover the adapters, `go test ./internal/engine`
  (contract), the callers' tests cover the port, `go test ./internal/sources ./internal/controlplane`,
  and `internal/e2e` runs the same scenarios against both adapters.
