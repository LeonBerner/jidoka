# internal/egress

The egress module is the proxy that a run's steps reach HTTPS hosts through. It puts credentials
in requests, so that steps never hold them. See
[What a step holds](../../SECURITY.md#what-a-step-holds) and
[ADR 0022](../../docs/adr/0022-credentials-stay-in-the-runners-proxy.md).

## Owns

- `internal/egress`:
  - the `Proxy` that a local or Docker runner serves to its runs, and its in-memory certificate
    authority
  - the `Credential` with its placeholder
  - `Access`, which turns a run's use of the proxy into the variables that tools read.
- `NewShared` (`shared.go`), the proxy of a Kubernetes install. It serves every run of the
  cluster, each once a runner registered it (`Registration`, `ServeRegistrations`). It holds
  values of its own that a registration binds by name.

## Invariants

### Filling in credentials

- **Read only bound hosts.** The proxy reads only connections to a host that one of the run's
  credentials is bound to. It tunnels every other connection unread.
- **Where a value goes.** The proxy fills in a placeholder's value only in a header, a Basic
  pair, or a query parameter that carries a key. It does so only for a bound host whose name is
  also the request's `Host`.
- **HTTPS unless a host says so.** A bound host binds its credential to HTTPS. Only a host with the
  prefix `http://` binds it to plain HTTP. Held by `TestPlainHTTPGetsNoValueThatIsBoundToHTTPS`.
- **Bodies stay as they are.** The proxy sends a body, a path and any other parameter as they
  are, because a forge or an API could publish them.
- **Wrong host.** A placeholder can go to a host that the proxy reads but that the placeholder is
  not bound to. The proxy then refuses it with a 403 and logs it.
- **One password for each run.** Each run has a password of its own for the proxy, which picks
  its credentials. `Run.Close` ends it and every connection that the run has open.
- **Values are read at each use.** The proxy reads a value at each use, so a new value applies to
  the next request. It refuses a value that is empty or has more than one line.
- **Answers.** Hiding values in answers is best effort. It covers headers and uncompressed
  bodies. It does not cover what follows a WebSocket upgrade, or a value that the host encodes.

### The shared proxy

- **Public hosts only.** A shared proxy reaches only public hosts on port 443, the credentials'
  own included. Held by `TestASharedProxyReachesOnlyPublicHosts`.
- **One run's credentials.** It fills in a registered run's credentials only for that run. It
  fills in none once the run is removed or its lifetime ends. Held by
  `TestARunsTokenIsFilledInOnlyForThatRun`.
- **Registrations.** It takes registrations only on a listener of their own, which steps never
  reach. Held by `TestOnlyTheRunnerRegistersARun`.

### Certificates and addresses

- **The authority's key.** The authority's key never leaves the process.
- **Leaf names.** A leaf's name is not the authority's, because OpenSSL would take that leaf for
  a self-signed certificate. Held by `TestACertificateIsNotNamedLikeItsIssuer`.
- **`PublicOnly`.** `PublicOnly` refuses a host that resolves to an internal address unless the
  operator named it. So a container cannot use a proxy on the host to reach what only the host
  should reach.
- **Jidoka inside a step.** `jidoka`'s own commands inside a step use `StepTransport`. On macOS,
  Go reads `SSL_CERT_FILE` only in a program at Go 1.27 or later. Go never uses a proxy for a
  loopback address.

### Boundaries

- **No config, no forge.** The module knows neither the runner's configuration nor the forge.
  `runner.Credentials` joins them.

## Tests

- `go test ./internal/egress` (contract). Its tests start servers on loopback addresses.
  [The spike's results](../../docs/credentials.md#which-tools-work-behind-the-proxy) show the
  harnesses' own behavior behind the proxy.
