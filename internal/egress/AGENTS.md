# internal/egress

The proxy a run's steps reach HTTPS hosts through, which puts credentials in requests so that
steps never hold them. See [What a step holds](../../SECURITY.md#what-a-step-holds) and
[ADR 0022](../../docs/adr/0022-credentials-stay-in-the-runners-proxy.md).

## Owns

- `internal/egress`: the `Proxy` a local or Docker runner serves to its runs, its in-memory
  certificate authority, the `Credential` with its placeholder, and `Access`, which turns a run's
  use of the proxy into the variables tools read.
- `NewShared` (`shared.go`), the proxy of a Kubernetes install. It serves every run of the cluster,
  each once a runner has registered it (`Registration`, `ServeRegistrations`), and holds values of
  its own that a registration binds by name.

## Invariants

- The proxy reads only connections to a host one of the run's credentials is bound to. It tunnels
  every other connection unread.
- A placeholder goes out as its value only in a header, a Basic pair, or a query parameter that
  carries a key, and only to a bound host whose name is also the request's `Host`. A body, a path
  and any other parameter are sent as they are, since a forge or an API could publish them. A
  placeholder sent to a host that the proxy reads, and that it is not bound to, is refused with a
  403 and logged.
- Each run has a password of its own for the proxy, which picks its credentials. `Run.Close` ends
  it and every connection the run has open.
- A shared proxy reaches only public hosts on port 443, the credentials' own included
  (`TestASharedProxyReachesOnlyPublicHosts`). It fills in a registered run's credentials only for
  that run, and none once the run is removed or its lifetime ends
  (`TestARunsTokenIsFilledInOnlyForThatRun`). It takes registrations only on a listener of their
  own, which steps never reach (`TestOnlyTheRunnerRegistersARun`).
- A value is read at each use, so a new one applies to the next request. One that is empty or has
  more than one line is refused.
- Hiding values in answers is best effort. It covers headers and uncompressed bodies, and not what
  follows a WebSocket upgrade or a value the host encodes.
- The authority's key never leaves the process. A leaf's name is not the authority's, which
  OpenSSL would take for a self-signed certificate (`TestACertificateIsNotNamedLikeItsIssuer`).
- `PublicOnly` refuses a host that resolves to an internal address unless the operator named it,
  so a container cannot use a proxy on the host to reach what only the host should.
- `jidoka`'s own commands inside a step use `StepTransport`: Go reads `SSL_CERT_FILE` on macOS
  only in a program at Go 1.27 or later, and never uses a proxy for a loopback address.
- It knows neither the runner's configuration nor the forge. `runner.Credentials` joins them.

## Tests

- `go test ./internal/egress` (contract). Its tests start servers on loopback addresses. The
  harnesses' own behavior behind the proxy is in
  [the spike's results](../../docs/credentials.md#which-tools-work-behind-the-proxy).
