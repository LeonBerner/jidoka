# internal/e2brunner

Runs each run in its own E2B sandbox, a Firecracker microVM that E2B hosts. See
[Runners](../../docs/runners.md#e2b-runner).

## Owns

- `internal/e2brunner`: the host side, `Connector`, which calls E2B's control API and each
  sandbox's envd over HTTP, and the sandbox side, `Inside`, which `jidoka inside e2b` runs.
- The sandbox layout below `Directory` (`/home/user/jidoka`): `request.json`, `result.json`, the
  event log under `runtime/`, the workspace under `work/` and the steps' home under `home/`.
- The `jidoka.managed-by`, `jidoka.runner-id` and `jidoka.run-id` metadata on each sandbox.
- The client for the parts of E2B it uses: `POST /v2/sandboxes`, `GET /v2/sandboxes`,
  `DELETE /sandboxes/{id}`, envd's `/files`, and `process.Process/Start` and `Connect` over the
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
- The spool holds only whole JSON lines whose sequence follows the last one, within
  `maxEventLineBytes` and `runner.MaxEventLogBytes`, because the control plane refuses a gap for
  good (`spool_test.go`). A stream that breaks off is connected again by the process's tag, and
  the events it lost are read from the event log in the sandbox
  (`TestABrokenStreamIsConnectedAgain`).
- An error that ends the process stream fails the run with its code and message
  (`TestAnErrorThatEndsTheProcessStreamFailsTheRun`).
- Imports only runner-side modules and the shared kernel (`TestImportsFollowTheDependencyRule`).

## Tests

- `go test ./internal/e2brunner` (contract). E2B is faked by `internal/fakee2b`, and the test
  binary runs the real `Inside` as the sandbox's process. The shared runner suite is in
  [internal/agentrunner](../agentrunner/AGENTS.md).
