# internal/dockerrunner

The Docker runner runs each run in its own hardened, ephemeral Docker container. See
[Runners](../../docs/runners.md#add-a-docker-runner).

## Owns

- `internal/dockerrunner`: the host side, `Connector`, which drives the `docker` CLI. It also owns
  the container side, `Inside`, which `jidoka inside docker` runs.
- The container layout: `/exchange` (`request.json`, `result.json`, the event log), `/work` and
  `/home/agent`, and the `jidoka.managed-by` and `jidoka.runner-id` labels.

## Invariants

### The container

- **Hardened.** Every container is `--rm`, non-root, `--read-only`, `--cap-drop=ALL` and
  `no-new-privileges`. It has PID, memory and CPU limits, and never mounts the host user's home.
  Held by `TestBuildRunArgsHardenedDefaults` and `TestProbeHarnessesUsesHardenedContainer`.
- **No secrets in argv.** The container gets placeholders for the forge token and `credentials`,
  and `JIDOKA_EGRESS`, its run's use of the egress proxy. These and the values of `env` reach it
  as a bare `-e NAME` from the process environment. They are never in argv or `request.json`.
- **The exchange directory.** Reads from the exchange directory reject links and FIFOs and have a
  size limit, because a step can write there. Held by `TestExchangeReadsRejectSymlinksAndFIFOs`.
- **A signed result.** The connector writes a new key as `result-key` next to `request.json`.
  `Inside` takes it before any step starts. The connector takes only a `result.json` that the key
  signed, because a step can write there. Held by `TestAResultTheRunsKeyDidNotSignIsRefused` and
  `TestSandboxRunsStepsAndWritesResult`.
- **The first process.** `--init=false` keeps `jidoka inside docker` the container's first process,
  as `runner.FirstProcess` needs.

### The network

- **Where the proxy listens.** `ListenForSteps` (`network.go`) picks where containers reach the
  proxy. On Linux it is the network's own gateway. On macOS, where Docker runs in a virtual
  machine, it is the loopback address behind `host.docker.internal`.
- **A reachable network.** `ListenForSteps` refuses a network whose containers could not reach
  the proxy. Held by `TestListenForStepsFindsTheAddressContainersReach`.
- **The default bridge.** `CheckRuntime` warns at startup when `docker.network` is unset. A
  container on Docker's default bridge reaches what the host reaches, a cloud metadata address
  included.

### Warm workspaces

- **The copy.** A run with `Warm` gets its copy of the warm workspace in its workspace and home
  before `docker run`. The run's `WarmStart.Line` reaches it as `JIDOKA_WARM`.
- **The build.** A build's setup runs as a run of its own container, hardened as every container
  is, with neither `GH_TOKEN` nor `env`.
- **A fresh token.** A run that had its warm workspace built for it gets a fresh forge token.
  The build took part of the hour that a GitHub App token lasts.
- **The store's scope.** The store's scope is the image's name and ID, so a new image starts
  over.

### Cleanup

- **Cancel and timeout.** Cancel and timeout run `docker rm -f`.
- **Orphans.** `SweepOrphans` removes only containers with this runner's ID label, so two runners
  on one host never remove each other's containers. Held by
  `TestSweepOrphansRemovesOnlyScopedManagedContainers`.

## Tests

- `go test ./internal/dockerrunner` (contract). The tests fake `docker`, so they need no Docker. The
  shared runner suite is in [internal/agentrunner](../agentrunner/AGENTS.md).
