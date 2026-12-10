# internal/agentrunner

The runner daemon, and the local, Docker, Kubernetes and E2B ways it runs a run.

## Owns

- `internal/agentrunner`: the `Daemon`, which turns `runner.yaml` into the runner's hello,
  probes its harnesses, sweeps what a crashed daemon left, and then runs on the runner SDK,
  [`api/runner/sdk`](../../api/runner/sdk), which speaks the
  [runner protocol](../../docs/runner-protocol.md); the `Executor` interface and its `Local`,
  `Docker`, `Kubernetes` and `E2B` implementations, each of which writes a run's events to its spool
  at `<data_directory>/runs/<id>/events.jsonl`; and `jidoka runner check`.

## Invariants

- Every runner kind passes the same two suites. `TestConformance` in `conformance_test.go` runs
  each executor's steps, and `TestProtocolConformance` runs each kind's daemon against the
  runner conformance suite, [`api/runner/conformance`](../../api/runner/conformance). Add a
  behavior to one of them, not to one kind. Only `docker`, `kubectl` and the E2B API are
  fake; the real sandbox code runs.
- This module talks to the control plane only through `api/runner/sdk`. It may import runner-side
  modules, the SDK and the shared kernel, never the control plane
  (`TestImportsFollowTheDependencyRule`). How a runner speaks the protocol belongs in the SDK,
  so every runner built on it gets it.
- A local step inherits only `environmentAllowlist` and the variables in `env`. `NewLocal`
  refuses to start when one in `env` is unset, or when the sandbox is on and cannot confine steps.
  It never runs steps unsandboxed instead.
- `login` with the sandbox never gives a step the real home. `Local` hands the runner package a
  `HomeSeed`, and the run's own `home/` is filled from it (`local_login_test.go`,
  `local_login_sandbox_test.go`). `login` without the sandbox gives the step the real `HOME`,
  `USER` and `LOGNAME` and seeds nothing, since an unsandboxed step can read the whole home anyway
  (`TestUnsandboxedLoginRunGetsTheRealHomeAndSeedsNothing`).
- A completion carries everything the run reported, with the tokens and cost of its stages
  added up (`TestACompletionCarriesEverythingTheRunReported`).

## Tests

- `go test ./internal/agentrunner` (contract). Its `TestMain` points `GIT_CONFIG_GLOBAL` at
  `/dev/null`, so a machine that signs commits runs it as CI does. Docker, Kubernetes and E2B
  are faked. `TestMain` also sets the fixture credentials and puts the fake `kubectl` and
  `docker` first on `PATH`, so a runner kind needs no environment of its own and the kinds run
  their conformance suites side by side. A fake cluster is the directory its `--context` names. The sandbox tests in
  `local_sandbox_test.go` and `local_login_sandbox_test.go` run on macOS and Linux. On macOS
  they fail inside another sandbox, since Seatbelt profiles do not nest. On Linux they skip
  where bwrap cannot run, and CI installs it. What differs by OS is in
  `local_sandbox_darwin_test.go` and `local_sandbox_linux_test.go`. `TestProtocolConformance`
  takes under a minute, as long as its slowest kind, Kubernetes.
