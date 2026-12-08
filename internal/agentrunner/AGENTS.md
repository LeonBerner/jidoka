# internal/agentrunner

The runner daemon, and the local, Docker and Kubernetes ways it runs a run.

## Owns

- `internal/agentrunner`: the `Daemon` that asks for runs, renews the lease, sends events and
  reports completion over the [runner protocol](../../docs/runner-protocol.md): one stream
  (`stream.go`), or a long poll (`longpoll.go`) when the control plane answers but a stream
  cannot reach it (`transport.pick` in `client.go`); the
  `Executor` interface and its `Local`, `Docker` and `Kubernetes` implementations; and
  `jidoka runner check`.
- Each run's spool under `<data_directory>/runs/<id>/`, removed when the run ends.

## Invariants

- Every runner kind passes the same suite, `TestConformance` in `conformance_test.go`. Add a
  behavior there, not to one kind. Only `docker` and `kubectl` are fake; the real sandbox code runs.
- This module talks to the control plane only through `api/runner/v1`. It may import runner-side
  modules and the shared kernel, never the control plane (`TestImportsFollowTheDependencyRule`).
- A local step inherits only `environmentAllowlist` and the variables in `env`. `NewLocal`
  refuses to start when one in `env` is unset, or when the sandbox is on and cannot confine steps.
  It never runs steps unsandboxed instead.
- `login` with the sandbox never gives a step the real home. `Local` hands the runner package a
  `HomeSeed`, and the run's own `home/` is filled from it (`local_login_test.go`,
  `local_login_darwin_test.go`). `login` without the sandbox gives the step the real `HOME`,
  `USER` and `LOGNAME` and seeds nothing, since an unsandboxed step can read the whole home anyway
  (`TestUnsandboxedLoginRunGetsTheRealHomeAndSeedsNothing`).
- The completion report outlives a stopping daemon. A Cancel from the control plane, in a
  heartbeat answer or pushed on the stream, stops the run; an unreachable control plane does not.
- Once a stream has worked, the daemon never falls back to the long poll. It redials, and each
  waiting slot sends `ready` again. Every behaviour in `daemon_test.go` runs over both links.
- Cancelling a stream's context does not end an open bidi stream. Close both its sides
  (`CloseRequest`, `CloseResponse`).
- A run whose ID fails `runnerv1.ValidRunID` is never taken, since the ID names its directories.

## Tests

- `GIT_CONFIG_GLOBAL=/dev/null go test ./internal/agentrunner` (contract). The variable is needed
  only on a machine that signs commits. Docker and Kubernetes are faked. The
  `local_sandbox_darwin_test.go` tests run on macOS and fail inside another sandbox, since
  Seatbelt profiles do not nest.
