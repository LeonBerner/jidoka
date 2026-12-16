# internal/kuberunner

Runs each run in its own gVisor Kubernetes Job, behind an egress proxy. See [Runners](../../docs/runners.md#kubernetes-runner).

## Owns

- `internal/kuberunner`: the `Connector` that drives `kubectl`, the Job manifest, the in-Job
  `jidoka inside prepare` and `run` commands, and the objects
  `jidoka kubernetes install` applies.
- `WarmImages` (`warmimage.go`) and the Job that builds one (`warm.go`): warm workspaces as images
  in `kubernetes.warm_repository`, and the in-Job `clone`, `setup` and `export` commands. See
  [ADR 0023](../../docs/adr/0023-warm-workspaces-on-kubernetes-are-images.md).

## Invariants

- The keys in `credentials` reach only the egress proxy's Pod, as files, and steps get placeholders
  (`TestOnlyTheEgressProxyGetsACredential`). A run starts only when the installed proxy names the
  same credentials and hosts as `runner.yaml` (`TestAProxyWithOtherCredentialsStopsTheRun`).
- In a run's Job only the agent container gets the Secret's `GH_TOKEN`, the keys in `env` and the run's GitHub
  token. The init container holds none of them, and proves the network is locked down (`ProbeNetwork`) before they
  enter the Pod (`TestJobGivesTheSecretOnlyToTheAgentContainer`,
  `TestTheRunsGitHubTokenReachesOnlyTheAgentContainer`).
- The runner process asks only for the Secret's name, to check it exists
  (`kubectl get secret -o name`). Its role can still read the Secret, since Kubernetes has no
  name-only grant and its Jobs mount the Secret anyway. The sandbox removes the run's token from the
  exchange volume once read. A run longer than its app token starts nothing.
- In a warm workspace's build only the `clone` init container gets a credential, the run's token or
  the Secret's `GH_TOKEN`, and it ends before the setup's container starts
  (`TestTheSetupsContainerGetsNoCredential`,
  `TestABuildClonesWithTheTokenAndSetsUpWithoutIt`).
- A run never fails because of its warm workspace. It starts cold when the build fails, a node
  cannot pull the image or the copy fails. An export that breaks off is never pushed
  (`TestARunWhoseWarmImageCannotBePulledStartsCold`, `TestACopyThatFailsLeavesTheRunCold`,
  `TestABrokenExportIsNotPushed`).
- Only the `warm` init container runs a warm workspace's image. It copies the workspace and home
  before anything secret is in the Pod. `prepare`, which probes the network, and the agent
  container always run the pinned runner image (`TestOnlyTheCopyRunsTheWarmImage`).
- The Job runs under `runtimeClassName: gvisor`, non-root, read-only root, all capabilities
  dropped, no service account token.
- The egress proxy is `egress.NewShared` in [`internal/egress`](../egress/AGENTS.md), which
  `ServeProxy` (`proxy.go`) serves. It allows only CONNECT to port 443 on allowed hosts that resolve
  to public addresses
  (`TestProxyDeniesUnapprovedAndInternalDestinations`). A new forge adds its hosts to `forgeHosts`.
- A failed Kubernetes call does not end a run; only a gone or stopped Pod does.
- Imports only runner-side modules and the shared kernel (`TestImportsFollowTheDependencyRule`).

## Tests

- `go test ./internal/kuberunner` (contract). `kubectl` is faked and the registry is in memory; no cluster is needed. The
  shared runner suite is in [internal/agentrunner](../agentrunner/AGENTS.md).
