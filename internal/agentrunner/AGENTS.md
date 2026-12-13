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
- `step_users` gives each run going at once an OS user of its own. `Local` holds a seat for
  each user, its credential and its sandbox, and a run holds one seat from start to end.
  `NewLocal` looks every user up once and refuses fewer users than slots, an unknown user,
  root, two users with one UID, and a runner that is not root: only from root does the kernel
  clear every capability a step would inherit. It makes `data_directory` and `work/` mode
  `0711`, refuses to start when a user cannot reach `work/`, and gives each run's directory to
  its user before the first step. Without the sandbox, a run gets `TMPDIR` in its own `tmp/`,
  since every step user can read `/tmp`. Before a run's first step and before its directory is
  removed, `killProcessesOf` kills every process of the seat's user and waits until none is
  left. A run whose user still has a process fails, and never starts beside it
  (`local_step_user_linux_test.go`). A step user belongs to the runner alone. `step_users` is a
  mode of the local runner, not a kind, so it has its own tests rather than a place in the
  conformance suites.
- A completion carries everything the run reported, with the tokens and cost of its stages
  added up (`TestACompletionCarriesEverythingTheRunReported`).
- With `warm_workspaces`, a local or Docker runner holds a `runner.WarmStore` and its hello says
  so (`TestTheHelloSaysWhetherTheRunnerKeepsWarmWorkspaces`). A setup runs in the run's own
  isolation with none of its secrets: a local one in the run's seat, its sandbox and user, with
  only `environmentAllowlist`, and a Docker one in a container of the run's image with no forge
  token and nothing of `env`. Two runs of a new key build it once (`TestConformance`).
  `jidoka runner check` reports the store's size.

## Tests

- `go test ./internal/agentrunner` (contract). Its `TestMain` points `GIT_CONFIG_GLOBAL` at
  `/dev/null`, so a machine that signs commits runs it as CI does. Docker, Kubernetes and E2B
  are faked. `TestMain` also sets the fixture credentials and puts the fake `kubectl` and
  `docker` first on `PATH`, so a runner kind needs no environment of its own and the kinds run
  their conformance suites side by side. A fake cluster is the directory its `--context` names. The sandbox tests in
  `local_sandbox_test.go` and `local_login_sandbox_test.go` run on macOS and Linux. On macOS
  they fail inside another sandbox, since Seatbelt profiles do not nest. On Linux they skip
  where bwrap cannot run, and CI installs it. What differs by OS is in
  `local_sandbox_darwin_test.go` and `local_sandbox_linux_test.go`. The tests in
  `local_step_user_linux_test.go` start steps as `nobody` and `daemon` and skip unless they run
  as root. They also skip when either user has a process running, which the runner would kill. CI
  builds the test binary as its own user and runs them with sudo:
  `sudo ./agentrunner.test -test.run StepUser` from this directory. `TestProtocolConformance`
  takes under a minute, as long as its slowest kind, Kubernetes.
- `JIDOKA_TEST_DOCKER_IMAGE=<image> go test -run '^TestProtocolConformanceOnRealDocker$' ./internal/agentrunner`
  (contract, on the real `docker`; skipped without the variable). It runs the runner
  conformance suite, the warm workspace cases included, on the Docker runner in a runner image
  built from this tree: `docker build --target runner -f deploy/docker/Dockerfile -t <image> .`.
  Each run's directories are bind-mounted, so `TMPDIR` must be a directory Docker shares. On
  Colima and Docker Desktop for Mac that is one under your home, not the default `/var/folders`.
