# internal/kuberunner

Runs each run in its own gVisor Kubernetes Job, behind an egress proxy. See [Runners](../../docs/runners.md#kubernetes-runner).

## Owns

- `internal/kuberunner`: the `Connector` that drives `kubectl`, the Job manifest, the in-Job
  `jidoka inside prepare` and `run` commands, and the objects
  `jidoka kubernetes install` applies.

## Invariants

- Only the agent container gets the credential Secret and the run's GitHub token. The init
  container holds neither, and proves the network is locked down (`ProbeNetwork`) before they
  enter the Pod (`TestJobGivesTheSecretOnlyToTheAgentContainer`,
  `TestTheRunsGitHubTokenReachesOnlyTheAgentContainer`).
- The runner process asks only for the Secret's name, to check it exists
  (`kubectl get secret -o name`). Its role can still read the Secret, since Kubernetes has no
  name-only grant and its Jobs mount the Secret anyway. The sandbox removes the run's token from the
  exchange volume once read. A run longer than its app token starts nothing.
- The Job runs under `runtimeClassName: gvisor`, non-root, read-only root, all capabilities
  dropped, no service account token.
- The egress proxy is `egress.ServeShared` in [`internal/egress`](../egress/AGENTS.md). It allows
  only CONNECT to port 443 on allowed hosts that resolve to public addresses
  (`TestProxyDeniesUnapprovedAndInternalDestinations`), and fills in no credential. A new forge adds its hosts to `forgeHosts`.
- A failed Kubernetes call does not end a run; only a gone or stopped Pod does.
- Imports only runner-side modules and the shared kernel (`TestImportsFollowTheDependencyRule`).

## Tests

- `go test ./internal/kuberunner` (contract). `kubectl` is faked; no cluster is needed. The
  shared runner suite is in [internal/agentrunner](../agentrunner/AGENTS.md).
