# internal/agentrunner

The runner daemon, and the local, Docker, Kubernetes and E2B ways it runs a run.

## Owns

- `internal/agentrunner`: the `Daemon`, which turns `runner.yaml` into the runner's hello,
  probes its harnesses, sweeps what a crashed daemon left, and then runs on the runner SDK,
  [`api/runner/sdk`](../../api/runner/sdk), which speaks the
  [runner protocol](../../docs/runner-protocol.md); the `Executor` interface and its `Local`,
  `Docker`, `Kubernetes` and `E2B` implementations, each of which writes a run's events to its spool
  at `<data_directory>/runs/<id>/events.jsonl`; the recovery of the runs a local runner lost
  (`local_recover.go`); and `jidoka runner check`.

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
- A local or Docker runner's steps hold placeholders for the forge token and for each entry in
  `credentials`. `NewLocal` and `NewDocker` refuse to start when one cannot be read, serve the
  [egress proxy](../egress/AGENTS.md), and stop it in `Close`
  (`TestStepsUseCredentialsTheyCannotRead`, `TestTheProxySendsTheFreshForgeToken`). On every kind of
  runner a run clones its home repository and cannot push to it
  (`TestARunReadsItsHomeRepositoryAndCannotWriteToIt`), and a run in a home repository reads its
  projects, cannot push to them and gets no credential for another repository of their owner
  (`TestARunInAHomeReadsItsProjectsAndCannotWriteToThem`). A local
  runner with neither the sandbox nor `step_users` warns that steps can read what it holds
  (`TestALocalRunnerWarnsWhenStepsCanReadItsCredentials`).
- `login` with the sandbox never gives a step the real home. `Local` hands the runner package a
  `HomeSeed`, and the run's own `home/` is filled from it (`local_login_test.go`,
  `local_login_sandbox_test.go`). `login` without the sandbox gives the step the real `HOME`,
  `USER` and `LOGNAME` and seeds nothing, since an unsandboxed step can read the whole home anyway
  (`TestUnsandboxedLoginRunGetsTheRealHomeAndSeedsNothing`).
- `step_users` gives each run going at once an OS user of its own, which belongs to the runner
  alone. `NewLocal` refuses fewer users than slots, an unknown user, root, two users with one
  UID, and a runner that is not root: only from root does the kernel clear every capability a
  step would inherit. Without the sandbox, a run gets `TMPDIR` in its own `tmp/`, since every
  step user can read `/tmp`. Before a run's first step and before its directory is removed,
  `killProcessesOf` kills every process of the run's user, and a run whose user still has a
  process fails instead of starting beside it (`local_step_user_linux_test.go`). `step_users` is
  a mode of the local runner, not a kind, so it has its own tests rather than a place in the
  conformance suites.
- A local runner that starts stops, reports and removes the runs it finds in `runs/` before it asks
  for one (`local_recover_test.go`). It stops the processes of every lost run before it reports any,
  since a reported job can run again at once. It removes `runs/<id>` last, and keeps it when a
  process may still be running or the report failed, so the next start finds the run.
  `Local.Execute` makes `runs/<id>` before `work/<id>`, so a `work/<id>` without one is a stray.
- A local runner holds `<data_directory>/runner.lock` while it runs, because it takes every run it
  finds there for a lost one (`TestASecondRunnerOnADataDirectoryRefusesToStart`). `Check` holds it
  too when it is free.
- A completion carries everything the run reported, with the tokens and cost of its stages
  added up (`TestACompletionCarriesEverythingTheRunReported`).
- With `warm_workspaces`, a local or Docker runner holds a `runner.WarmStore`, a Kubernetes runner
  `kuberunner.WarmImages` and an E2B runner `e2brunner.WarmSnapshots`, and the hello says so
  (`TestTheHelloSaysWhetherTheRunnerKeepsWarmWorkspaces`). A setup runs in the run's own
  isolation with none of its secrets: a local one in the run's seat, its sandbox and user, with
  only `environmentAllowlist`, and a Docker one in a container of the run's image with no forge
  token and nothing of `env`. The others are in
  [internal/kuberunner](../kuberunner/AGENTS.md) and [internal/e2brunner](../e2brunner/AGENTS.md). Two runs of a new key build it once (`TestConformance`).
  `jidoka runner check` reports the store's size.

## Tests

- `go test ./internal/agentrunner` (contract). Docker, Kubernetes and E2B are faked, and
  `TestMain` sets up git, the fixture credentials and the fake `kubectl` and `docker`, so it
  needs no environment of its own. `TestProtocolConformance` takes under a minute.
- The sandbox tests (`local_sandbox_test.go`, `local_login_sandbox_test.go`) fail on macOS
  inside another sandbox, since Seatbelt profiles do not nest, and skip on Linux where bwrap
  cannot run.
- The tests in `local_step_user_linux_test.go` start steps as `nobody` and `daemon`. They skip
  unless they run as root, and when either user has a process running, which the runner would
  kill. They share those users, so they run in one process: CI builds the test binary as its own
  user and runs them with sudo:
  `sudo JIDOKA_TEST_PROCESSES=1 ./agentrunner.test -test.run StepUser` from this directory.
- `JIDOKA_TEST_DOCKER_IMAGE=<image> go test -run '^TestProtocolConformanceOnRealDocker$' ./internal/agentrunner`
  (contract, on the real `docker`; skipped without the variable;
  `-run 'TestStepsUseCredentialsTheyCannotRead/real'` checks the egress proxy the same way). It runs the runner
  conformance suite, the warm workspace cases included, on the Docker runner in a runner image
  built from this tree: `docker build --target runner -f deploy/docker/Dockerfile -t <image> .`.
  Each run's directories are bind-mounted, so `TMPDIR` must be a directory Docker shares. On
  Colima and Docker Desktop for Mac that is one under your home, not the default `/var/folders`.
