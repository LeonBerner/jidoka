# internal/kuberunner

Runs each run in its own gVisor Kubernetes Job, behind an egress proxy. See
[Runners](../../docs/runners.md#kubernetes-runner).

## Owns

- `internal/kuberunner`: the `Connector` that drives `kubectl`, the Job manifest, the in-Job
  `jidoka inside prepare` and `run` commands, and the objects
  `jidoka kubernetes install` applies.
- `WarmImages` (`warmimage.go`) and the Job that builds one (`warm.go`): warm workspaces as images
  in `kubernetes.warm_repository`, and the in-Job `clone`, `setup` and `export` commands. See
  [ADR 0023](../../docs/adr/0023-warm-workspaces-on-kubernetes-are-images.md).

## Invariants

- The keys in `credentials` and the Secret's `GH_TOKEN` reach only the egress proxy's Pod, as files
  (`TestOnlyTheEgressProxyGetsACredential`). A run starts only when the installed proxy names the
  same credentials as `runner.yaml` (`TestAProxyWithOtherCredentialsStopsTheRun`).
- The runner registers each run with the egress proxy before its Job starts (`register.go`). It
  registers a random password, the run's forge tokens and the keys in `credentials`. Each token
  and key has a random placeholder and its hosts. It removes the run once the Job is gone. No
  container of the Pod gets a token or a key in `credentials`, only the placeholders and the
  password, with its request (`TestTheRunsTokensReachNoContainerOfThePod`). Only the agent container
  gets the keys in `env` (`TestJobGivesTheSecretOnlyToTheAgentContainer`). The init container proves
  the network is locked down (`ProbeNetwork`) before any step runs.
- A proxy that restarted lost the run and its certificate. A run that failed because of it says
  so (`TestARunTheProxyLostSaysSo`).
- The runner process asks only for the Secret's name, to check it exists
  (`kubectl get secret -o name`). Its role can still read the Secret, since Kubernetes has no
  name-only grant and its Jobs mount the Secret anyway. A run longer than its app token starts
  nothing.
- In a warm workspace's build, only the `clone` init container gets the password that picks the
  run's token. The connector sends it once the container starts, and the container removes it
  from the exchange volume once it reads it. The container ends before the setup's container
  starts. The setup's container gets a password that picks nothing
  (`TestTheSetupsContainerGetsNoCredential`,
  `TestABuildClonesWithTheTokenAndSetsUpWithoutIt`).
- A run never fails because of its warm workspace. It starts cold when the build fails, a node
  cannot pull the image or the copy fails. The build never pushes an export that breaks off
  (`TestARunWhoseWarmImageCannotBePulledStartsCold`, `TestACopyThatFailsLeavesTheRunCold`,
  `TestABrokenExportIsNotPushed`).
- Only the `warm` init container runs a warm workspace's image. It copies the workspace and home
  before anything secret is in the Pod. `prepare`, which probes the network, and the agent
  container always run the pinned runner image (`TestOnlyTheCopyRunsTheWarmImage`).
- The Job runs under `runtimeClassName: gvisor`, non-root, read-only root, all capabilities
  dropped, no service account token.
- The egress proxy is `egress.NewShared` in [`internal/egress`](../egress/AGENTS.md), which
  `ServeProxy` (`proxy.go`) serves on port 3128 for steps, and on `127.0.0.1:3129` for the
  registrations the runner sends with `kubectl exec`. It allows only CONNECT to port 443 on allowed
  hosts that resolve to public addresses
  (`TestProxyDeniesUnapprovedAndInternalDestinations`). A new forge adds its hosts to `forgeHosts`.
- A failed Kubernetes call does not end a run. Only a gone or stopped Pod ends it.

## Tests

- `go test ./internal/kuberunner` (contract). `kubectl` is faked and the registry is in memory,
  so no cluster is needed. The shared runner suite is in
  [internal/agentrunner](../agentrunner/AGENTS.md).
