# internal/agentrunner

This module is the runner daemon, with the local, Docker and Kubernetes ways in which it runs a
run.

## Owns

- **The daemon.** `internal/agentrunner` holds the `Daemon`. It turns `runner.yaml` into the
  runner's hello, probes its harnesses and sweeps what a crashed daemon left. Then it runs on the
  runner SDK, [`api/runner/sdk`](../../api/runner/sdk), which speaks the
  [runner protocol](../../docs/runner-protocol.md).
- **Executors.** The `Executor` interface has a `Local`, a `Docker` and a `Kubernetes`
  implementation. Each one writes the events of a run to its spool at
  `<data_directory>/runs/<id>/events.jsonl`.
- **Recovery.** `local_recover.go` recovers the runs that a local runner lost.
- **The check.** `jidoka runner check`.

## Invariants

### One behavior for every runner kind

- Every runner kind passes the same two suites. `TestConformance` in `conformance_test.go` runs
  the steps of each executor. `TestProtocolConformance` runs the daemon of each kind against the
  runner conformance suite, [`api/runner/conformance`](../../api/runner/conformance).
- Add a behavior to one of the suites, not to one kind. Only `docker` and `kubectl` are fake, and
  the real sandbox code runs.
- This module talks to the control plane only through `api/runner/sdk`. It can import runner-side
  modules, the SDK and the shared kernel, but never the control plane
  (`TestImportsFollowTheDependencyRule`).
- How a runner speaks the protocol belongs in the SDK, so that every runner built on it gets it.

### Environment and credentials

- A local step inherits only `environmentAllowlist` and the variables in `env`.
- `NewLocal` refuses to start when a variable in `env` is unset. It also refuses when the sandbox
  is on and cannot confine steps. It never runs steps unsandboxed instead.
- The steps of a local or Docker runner hold placeholders for the forge token and for each entry
  in `credentials`. `NewLocal` and `NewDocker` refuse to start when they cannot read one.
- A local or Docker runner serves the [egress proxy](../egress/AGENTS.md), and stops it in
  `Close` (`TestStepsUseCredentialsTheyCannotRead`, `TestTheProxySendsTheFreshForgeToken`).
- On every kind of runner, a run clones its home repository and cannot push to it
  (`TestARunReadsItsHomeRepositoryAndCannotWriteToIt`).
- A run in a home repository reads its projects and cannot push to them. It gets no credential
  for another repository of their owner (`TestARunInAHomeReadsItsProjectsAndCannotWriteToThem`).
- A local runner with neither the sandbox nor `step_users` warns that steps can read what it
  holds (`TestALocalRunnerWarnsWhenStepsCanReadItsCredentials`).

### Login mode

- `login` with the sandbox never gives a step the real home. `Local` hands the runner package a
  `HomeSeed`, and the runner package fills the run's own `home/` from it
  (`local_login_test.go`, `local_login_sandbox_test.go`).
- `login` without the sandbox gives the step the real `HOME`, `USER` and `LOGNAME`, and seeds
  nothing. The reason is that an unsandboxed step can read the whole home anyway
  (`TestUnsandboxedLoginRunGetsTheRealHomeAndSeedsNothing`).

### Step users

- `step_users` gives each run that goes at the same time an OS user of its own. The user belongs
  to the runner alone.
- `NewLocal` refuses fewer users than slots, an unknown user, root, and two users with one UID.
  It also refuses a runner that is not root. The reason is that only from root does the kernel
  clear every capability that a step would inherit.
- Without the sandbox, a run gets `TMPDIR` in its own `tmp/`, because every step user can read
  `/tmp`.
- `killProcessesOf` kills every process of the user of the run before its first step. It does
  so again before the runner removes the directory of the run. If that user still has a
  process, the run fails and does not start beside it (`local_step_user_linux_test.go`).
- `step_users` is a mode of the local runner, not a kind. It therefore has its own tests, not a
  place in the conformance suites.

### Lost runs

- A local runner that starts stops, reports and removes the runs that it finds in `runs/`. It
  does this before it asks for a run (`local_recover_test.go`).
- The runner stops the processes of every lost run before it reports any run, because a reported
  job can run again at once.
- The runner removes `runs/<id>` last. It keeps `runs/<id>` when a process can still be running or
  the report failed, so that the next start finds the run.
- `Local.Execute` makes `runs/<id>` before `work/<id>`, so a `work/<id>` without a `runs/<id>` is
  a stray.
- A local runner holds `<data_directory>/runner.lock` while it runs, because it takes every run
  that it finds there for a lost one (`TestASecondRunnerOnADataDirectoryRefusesToStart`). `Check`
  holds the lock too when it is free.

### Completions

- A completion carries everything that the run reported, with the tokens and the cost of its
  stages added up (`TestACompletionCarriesEverythingTheRunReported`).

### Warm workspaces

- With `warm_workspaces`, a local or Docker runner holds a `runner.WarmStore`, and a Kubernetes
  runner holds `kuberunner.WarmImages`. The hello says so
  (`TestTheHelloSaysWhetherTheRunnerKeepsWarmWorkspaces`).
- A setup runs in the run's own isolation, with none of its secrets.
  - A local setup runs in the seat of the run, with its sandbox and its user, and with only
    `environmentAllowlist`.
  - A Docker setup runs in a container of the image of the run, with no forge token and nothing
    of `env`.
  - [internal/kuberunner](../kuberunner/AGENTS.md) holds the Kubernetes setup.
- Two runs of a new key build its warm workspace once (`TestConformance`).
- `jidoka runner check` reports the size of the store.

## Tests

- `go test ./internal/agentrunner` (contract). Docker and Kubernetes are fakes. `TestMain` sets up
  git, the fixture credentials and the fake `kubectl` and `docker`, so the package needs no
  environment of its own. `TestProtocolConformance` takes under a minute.
- The sandbox tests (`local_sandbox_test.go`, `local_login_sandbox_test.go`) fail on macOS inside
  another sandbox, because Seatbelt profiles do not nest. They skip on Linux where bwrap cannot
  run.
- The tests in `local_step_user_linux_test.go` start steps as `nobody` and `daemon`. They skip
  unless they run as root. They also skip when either user has a process running, because the
  runner would kill it.
- The step user tests share those users, so they run in one process. CI builds the test binary as
  its own user and runs the tests with sudo from this directory:
  `sudo JIDOKA_TEST_PROCESSES=1 ./agentrunner.test -test.run StepUser`.
- `JIDOKA_TEST_DOCKER_IMAGE=<image> go test -run '^TestProtocolConformanceOnRealDocker$' ./internal/agentrunner`
  (contract, on the real `docker`) skips without the variable. It runs the runner conformance
  suite on the Docker runner, with the warm workspace cases.
  `-run 'TestStepsUseCredentialsTheyCannotRead/real'` checks the egress proxy in the same way.
- The real Docker tests use a runner image built from this tree:
  `docker build --target runner -f deploy/docker/Dockerfile -t <image> .`.
- The real Docker tests bind-mount the directories of each run, so `TMPDIR` must be a directory
  that Docker shares. On Colima and Docker Desktop for Mac, that is a directory under your home,
  not the default `/var/folders`.
