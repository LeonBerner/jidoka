# internal/dockerrunner

Runs each run in its own hardened, ephemeral Docker container. See [Runners](../../docs/runners.md#docker-runner).

## Owns

- `internal/dockerrunner`: the host side, `Connector`, which drives the `docker` CLI, and the
  container side, `Inside`, which `jidoka inside docker` runs.
- The container layout: `/exchange` (`request.json`, `result.json`, the event log), `/work` and
  `/home/agent`, and the `jidoka.managed-by` and `jidoka.runner-id` labels.

## Invariants

- Every container is `--rm`, non-root, `--read-only`, `--cap-drop=ALL`, `no-new-privileges`, with
  PID, memory and CPU limits, and never mounts the host user's home
  (`TestBuildRunArgsHardenedDefaults`, `TestProbeHarnessesUsesHardenedContainer`).
- The container gets placeholders for the forge token and `credentials`, and `JIDOKA_EGRESS`, its
  run's use of the egress proxy. They and the values of `env` reach it as a bare `-e NAME` from
  the process environment, never in argv or `request.json`.
- `ListenForSteps` (`network.go`) picks where containers reach the proxy: the network's own gateway
  on Linux, and the loopback address behind `host.docker.internal` on macOS, where Docker runs in a
  virtual machine. It refuses a network whose containers could not reach it
  (`TestListenForStepsFindsTheAddressContainersReach`).
- `CheckRuntime` warns at startup when `docker.network` is unset, since a container on Docker's
  default bridge reaches what the host reaches, a cloud metadata address included.
- A run with `Warm` gets its copy of the warm workspace in its workspace and home before
  `docker run`. A build's setup runs as a run of its own container, hardened as every container
  is, with neither `GH_TOKEN` nor `env`. The run's `WarmStart.Line` reaches it as
  `JIDOKA_WARM`, and a run whose warm workspace was built for it gets a fresh forge token, since
  the build took part of the hour a GitHub App token lasts. The store's scope is the image's name
  and ID, so a new image starts over.
- Cancel and timeout run `docker rm -f`. `SweepOrphans` removes only containers with this runner's
  ID label (`TestSweepOrphansRemovesOnlyScopedManagedContainers`).
- Reads from the exchange directory reject links and FIFOs and are bounded, since a step can
  write there (`TestExchangeReadsRejectSymlinksAndFIFOs`).
- Imports only runner-side modules and the shared kernel (`TestImportsFollowTheDependencyRule`).

## Tests

- `go test ./internal/dockerrunner` (contract). `docker` is faked; no Docker is needed. The
  shared runner suite is in [internal/agentrunner](../agentrunner/AGENTS.md).
