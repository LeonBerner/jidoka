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
- Secret values (`GH_TOKEN`, `env` variables, a proxy URL with credentials) reach the container as
  a bare `-e NAME` from the process environment, never in argv or `request.json`.
- `CheckRuntime` warns at startup when `docker.network` is unset, since a container on Docker's
  default bridge reaches what the host reaches, a cloud metadata address included.
- Cancel and timeout run `docker rm -f`. `SweepOrphans` removes only containers with this runner's
  ID label (`TestSweepOrphansRemovesOnlyScopedManagedContainers`).
- Reads from the exchange directory reject links and FIFOs and are bounded, since a step can
  write there (`TestExchangeReadsRejectSymlinksAndFIFOs`).
- Imports only runner-side modules and the shared kernel (`TestImportsFollowTheDependencyRule`).

## Tests

- `go test ./internal/dockerrunner` (contract). `docker` is faked; no Docker is needed. The
  shared runner suite is in [internal/agentrunner](../agentrunner/AGENTS.md).
