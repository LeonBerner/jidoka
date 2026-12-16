# internal/e2brunner

Runs each run in its own E2B sandbox, a Firecracker microVM that E2B hosts. See
[Runners](../../docs/runners.md#e2b-runner).

## Owns

- `internal/e2brunner`: the host side, `Connector`, which calls E2B's control API and each
  sandbox's envd over HTTP, and the sandbox side: `Inside`, `Clone` and `SetUp`, which
  `jidoka inside e2b`, `e2b-clone` and `e2b-setup` run.
- `WarmSnapshots` (`warm.go`): which snapshot holds each project's warm workspace, in
  `<data_directory>/e2b-warm.json`.
- The sandbox layout below `Directory` (`/home/user/jidoka`): `request.json`, `result.json`, the
  event log under `runtime/`, the workspace under `work/` and the steps' home under `home/`.
- The `jidoka.managed-by`, `jidoka.runner-id` and `jidoka.run-id` metadata on each sandbox.
- The client for the parts of E2B it uses: `POST /v2/sandboxes`, `GET /v2/sandboxes`,
  `DELETE /sandboxes/{id}`, `POST /sandboxes/{id}/snapshots`, `GET /snapshots`,
  `DELETE /templates/{id}`, which deletes a snapshot, envd's `/files`, and `process.Process/Start` and `Connect` over the
  Connect protocol with its JSON codec. [`internal/fakee2b`](../fakee2b/AGENTS.md) answers the same.

## Invariants

- The API key goes only to the control API, in `X-API-Key`. A call to envd carries the sandbox's
  own access token, and no redirect is followed, so the key never reaches a sandbox
  (`TestARunsSecretsReachOnlyItsProcess`, whose fake refuses an envd call with the key).
- The run's token and the values of `env` reach the sandbox only in the Start request's `envs`.
  `request.json` holds no token (`TestARunsSecretsReachOnlyItsProcess`).
- Every sandbox is killed when `Execute` returns: after success, failure, cancel and timeout, and
  after a create whose answer was lost, found by its `jidoka.run-id`
  (`TestTheSandboxIsKilledHoweverTheRunEnds`). Its E2B timeout is the run's timeout plus the setup
  allowance, so E2B kills one the runner forgot. `SweepOrphans` kills only sandboxes with this
  runner's ID, across every page of the list (`TestSweepOrphansKillsOnlyThisRunnersSandboxes`).
  The ID covers the host name, since every machine on an E2B team sees the same sandboxes.
- `allowed_hosts` becomes the sandbox's network rule: deny `0.0.0.0/0`, allow the hosts
  (`TestAllowedHostsAreASandboxsOnlyWayOut`).
- The process's stdout reaches the spool through `runner.Spool`
  ([internal/runner](../runner/AGENTS.md)). A stream that breaks off is connected again by the
  process's tag, and the events it lost are read from the event log in the sandbox
  (`TestABrokenStreamIsConnectedAgain`).
- An error that ends the process stream fails the run with its code and message
  (`TestAnErrorThatEndsTheProcessStreamFailsTheRun`).
- A warm workspace is built in a sandbox of its own. The run's token reaches only the process that
  clones, which ends before the setup starts, and nothing of `env` enters the sandbox
  (`TestTheSetupsSandboxGetsTheTokenOnlyToClone`). Its snapshot leaves the memory out, since the
  memory could hold the token: never fall back to a full snapshot.
- A run never fails because of its warm workspace. It starts cold from the template when the build
  fails or E2B makes no sandbox from the snapshot (`TestABuildThatFailsLeavesTheRunCold`,
  `TestARunWhoseSnapshotIsGoneStartsCold`).
- E2B never deletes a snapshot itself. One that a new key replaced is deleted once no run goes
  from it (`TestAReplacedSnapshotStaysWhileARunGoesFromIt`), and `SweepOrphans` deletes those
  named for this runner that its index does not name
  (`TestSweepOrphansDeletesOnlyThisRunnersUnusedSnapshots`).
- `inside` removes the `result.json` an earlier process left before it does anything, since a
  snapshot and the two halves of a build carry one.
- Imports only runner-side modules and the shared kernel (`TestImportsFollowTheDependencyRule`).

## Tests

- `go test ./internal/e2brunner` (contract). E2B is faked by `internal/fakee2b`, and the test
  binary runs the real `Inside` as the sandbox's process. The shared runner suite is in
  [internal/agentrunner](../agentrunner/AGENTS.md).
