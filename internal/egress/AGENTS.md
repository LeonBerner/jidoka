# internal/egress

The proxy that a run's steps reach HTTPS hosts through. It puts credentials in requests, so that
steps never hold them. See [What a step holds](../../SECURITY.md#what-a-step-holds) and
[ADR 0022](../../docs/adr/0022-credentials-stay-in-the-runners-proxy.md).

## Owns

- `internal/egress`:
  - the `Proxy` that a local or Docker runner serves to its runs, and its in-memory certificate
    authority
  - the `Credential` with its placeholder
  - `Access`, which turns a run's use of the proxy into the variables that tools read.
- `NewShared` (`shared.go`), the proxy of a Kubernetes install. It serves every run of the cluster,
  each once a runner has registered it (`Registration`, `ServeRegistrations`). It holds values of
  its own that a registration binds by name.

## Invariants

- The proxy reads only connections to a host that one of the run's credentials is bound to. It tunnels
  every other connection unread.
- The proxy puts a placeholder's value in place of the placeholder only in a header, a Basic pair,
  or a query parameter that carries a key. It does so only for a bound host whose name is also the
  request's `Host`. The proxy sends a body, a path and any other parameter as they are, because a
  forge or an API could publish them. A placeholder can go to a host that the proxy reads but
  that the placeholder is not bound to. The proxy then refuses it with a 403 and logs it.
- Each run has a password of its own for the proxy, which picks its credentials. `Run.Close` ends
  it and every connection the run has open.
- A shared proxy reaches only public hosts on port 443, the credentials' own included
  (`TestASharedProxyReachesOnlyPublicHosts`). It fills in a registered run's credentials only for
  that run. It fills in none once the run is removed or its lifetime ends
  (`TestARunsTokenIsFilledInOnlyForThatRun`). It takes registrations only on a listener of their
  own, which steps never reach (`TestOnlyTheRunnerRegistersARun`).
- The proxy reads a value at each use, so a new one applies to the next request. It refuses a
  value that is empty or has more than one line.
- Hiding values in answers is best effort. It covers headers and uncompressed bodies, and not what
  follows a WebSocket upgrade or a value the host encodes.
- The authority's key never leaves the process. A leaf's name is not the authority's, which
  OpenSSL would take for a self-signed certificate (`TestACertificateIsNotNamedLikeItsIssuer`).
- `PublicOnly` refuses a host that resolves to an internal address unless the operator named it.
  So a container cannot use a proxy on the host to reach what only the host is meant to reach.
- `jidoka`'s own commands inside a step use `StepTransport`. On macOS, Go reads `SSL_CERT_FILE`
  only in a program at Go 1.27 or later. Go never uses a proxy for a loopback address.
- It knows neither the runner's configuration nor the forge. `runner.Credentials` joins them.

## Tests

- `go test ./internal/egress` (contract). Its tests start servers on loopback addresses.
  [The spike's results](../../docs/credentials.md#which-tools-work-behind-the-proxy) show the
  harnesses' own behavior behind the proxy.
