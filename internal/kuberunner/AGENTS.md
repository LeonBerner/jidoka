# internal/kuberunner

The Kubernetes runner runs each run in its own gVisor Kubernetes Job, behind an egress proxy. See
[Runners](../../docs/runners.md#add-a-kubernetes-runner).

## Owns

- `internal/kuberunner`: the `Connector` that drives `kubectl`, the Job manifest, the in-Job
  `jidoka inside prepare` and `run` commands, and the objects that `jidoka kubernetes install`
  applies.
- `WarmImages` (`warmimage.go`) and the Job that builds one (`warm.go`): warm workspaces as images
  in `kubernetes.warm_repository`, and the in-Job `clone`, `setup` and `export` commands. See
  [ADR 0023](../../docs/adr/0023-warm-workspaces-on-kubernetes-are-images.md).

## Invariants

### Credentials

- **Secrets reach only the proxy.** The keys in `credentials` and the Secret's `GH_TOKEN` reach
  only the egress proxy's Pod, as files. A step then cannot read them. Held by
  `TestOnlyTheEgressProxyGetsACredential`.
- **The proxy must match.** A run starts only when the installed proxy names the same
  credentials as `runner.yaml`. Held by `TestAProxyWithOtherCredentialsStopsTheRun`.
- **Registration.** The runner registers each run with the egress proxy before its Job starts
  (`register.go`). It registers a random password, the run's forge tokens and the keys in
  `credentials`. Each token and key has a random placeholder and its hosts. The runner removes
  the run once the Job is gone.
- **No container holds a token.** No container of the Pod gets a token or a key in
  `credentials`. It gets only the placeholders and the password, with its request. Held by
  `TestTheRunsTokensReachNoContainerOfThePod`.
- **`env` reaches only the agent.** Only the agent container gets the keys in `env`. Held by
  `TestJobGivesTheSecretOnlyToTheAgentContainer`.
- **The network is checked first.** The init container proves that the network is locked down
  (`ProbeNetwork`) before any step runs.
- **A lost run says so.** A proxy that restarted lost the run and its certificate. A run that
  failed because of it says so, so a person knows to run it again. Held by
  `TestARunTheProxyLostSaysSo`.
- **The runner names the Secret only.** The runner process asks only for the Secret's name, to
  check that it exists (`kubectl get secret -o name`). Its role can still read the Secret,
  because Kubernetes has no name-only grant and its Jobs mount the Secret anyway.
- **Token lifetime.** A run longer than its app token starts nothing.

### Warm workspaces

- **Only `clone` gets a real password.** In a warm workspace's build, only the `clone` init
  container gets the password that picks the run's token. The connector sends it once the
  container starts. The container removes it from the exchange volume once it reads it, and ends
  before the setup's container starts. Held by `TestABuildClonesWithTheTokenAndSetsUpWithoutIt`.
- **The setup gets nothing.** The setup's container gets a password that picks nothing. Held by
  `TestTheSetupsContainerGetsNoCredential`.
- **A run never fails for its warm workspace.** A run starts cold when the build fails, when a
  node cannot pull the image, or when the copy fails. Held by
  `TestARunWhoseWarmImageCannotBePulledStartsCold` and `TestACopyThatFailsLeavesTheRunCold`.
- **No broken exports.** The build never pushes an export that breaks off. Held by
  `TestABrokenExportIsNotPushed`.
- **Only the copy runs the warm image.** Only the `warm` init container runs a warm workspace's
  image. It copies the workspace and home before anything secret is in the Pod. `prepare`, which
  probes the network, and the agent container always run the pinned runner image. Held by
  `TestOnlyTheCopyRunsTheWarmImage`.

### The Job and the proxy

- **Hardened Job.** The Job runs under `runtimeClassName: gvisor`, non-root, with a read-only
  root, all capabilities dropped and no service account token.
- **The proxy server.** The egress proxy is `egress.NewShared` in
  [`internal/egress`](../egress/AGENTS.md). `ServeProxy` (`proxy.go`) serves it on port 3128 for
  steps. It serves it on `127.0.0.1:3129` for the registrations that the runner sends with
  `kubectl exec`.
- **Allowed destinations.** The proxy allows only CONNECT to port 443 on allowed hosts that
  resolve to public addresses. A new forge adds its hosts to `forgeHosts`. Held by
  `TestProxyDeniesUnapprovedAndInternalDestinations`.
- **A signed result.** The connector sends a new result key in the run's request. The agent and
  setup containers remove the request once they read it, before any step starts. The connector
  takes only a `result.json` that the key signed. Held by `TestNoStepFindsTheResultKey`.
- **What ends a run.** A failed Kubernetes call does not end a run. Only a Pod that is gone or
  stopped ends it, because a failed Kubernetes call says nothing about the agent.

## Tests

- `go test ./internal/kuberunner` (contract). The tests fake `kubectl` and keep the registry in
  memory, so they need no cluster. The shared runner suite is in
  [internal/agentrunner](../agentrunner/AGENTS.md).
