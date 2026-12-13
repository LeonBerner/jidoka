# api

The contracts: the public API that the web app, the CLI and MCP call, and the runner protocol.

## Owns

- `api/jidoka/v1`: the public API as protobuf ([ADR 0003](../docs/adr/0003-api-contract.md)),
  with the generated Go messages, the Connect handlers in `jidokav1connect` and the MCP tool
  list in `jidokav1mcp`. The TypeScript client in `internal/controlplane/web/src/gen` is
  generated from it too.
- `api/events/v1`: the job event log, one plain Go struct per event type and the stored
  record ([ADR 0007](../docs/adr/0007-job-event-log.md)).
- `api/runner/v1`: the runner protocol, every payload between the control plane and runners,
  and the rules both sides apply, such as what a merge step is. It is plain Go, carried by
  Connect with `runnerv1.Codec`, a JSON codec ([ADR 0015](../docs/adr/0015-runner-protocol-over-one-stream.md)).
  [docs/runner-protocol.md](../docs/runner-protocol.md) is its spec. Change the spec with the types.
- `api/runner/sdk`: a runner's side of the protocol in Go. `Run` holds one stream
  (`stream.go`), or a long poll (`longpoll.go`) when the control plane answers but a stream
  cannot reach it (`transport.pick` in `client.go`), and serves each slot: it takes a run,
  renews its lease, sends its events from the spool (`spool.go`) and reports its completion
  (`run.go`). An `Executor` runs the run and appends its events to the spool, with `EventLog`
  or its own writer. Jidoka's runners in `internal/agentrunner` run on it. `sdk/example` is a
  runner of under 150 lines on it, the start for a runner of your own.
- `api/runner/conformance`: the suite every runner passes. `Run` plays a control plane for
  each case (`plane.go`), starts the runner against it, and checks what the runner sends
  against the spec (`conformance.go`).

## Invariants

- `api` imports nothing else in Jidoka (`TestImportsFollowTheDependencyRule` in
  [`internal/archtest`](../internal/archtest/imports_test.go)).
- A change to the public API starts in a `.proto` file. Run `just generate` and commit the
  output. Never edit `*.pb.go`, `jidokav1connect`, `jidokav1mcp` or the web client by hand.
  CI fails when the generated files differ.
- Every method sets `(jidoka.v1.access)`. A method without it is closed
  (`TestEveryMethodInTheContractStatesItsAccess` in `internal/controlplane`).
- A method with `(jidoka.v1.mcp_tool) = true` is an MCP tool. MCP has no actions of its own
  (`TestMCPToolListIsTheContract` in `internal/controlplane`).
- Every runner payload is pinned in `runner/v1/testdata/*.json`, with every field set
  (`TestEveryPayloadMatchesItsGoldenJSON`, `TestEveryWireTypeIsPinned`). Rewrite them with
  `go test ./api/runner/v1 -update`, then read the diff: it is a change to the wire.
- `api/runner/sdk` and `api/runner/conformance` import only `api/runner/v1`, and the example
  only those two, so a runner outside Jidoka can use them (`TestImportsFollowTheDependencyRule`).
  The SDK's exported names are few: `Run`, `Config`, `Executor`, `EventLog`, `OpenEventLog`
  and `RefreshToken`. Keep the rest unexported.
- The spec, the types and the suite change together. Each case of the suite quotes the sentence
  of [docs/runner-protocol.md](../docs/runner-protocol.md) it checks, and so does each check
  the control plane of a case makes on every message. A rule the suite checks is one the spec
  states.
- A case of what a runner may leave out, such as warm workspaces, runs only for a runner whose
  hello says it offers it, and skips for the rest.
- Every runner passes the suite: the example (`example_test.go`) and the local, Docker and
  Kubernetes runners (`TestProtocolConformance` in `internal/agentrunner`). A behavior of the
  protocol is tested there, not in one runner's own tests
  ([ADR 0017](../docs/adr/0017-runner-sdk-and-conformance-suite.md)).
- The SDK's report outlives a stopping `Run`. A Cancel from the control plane, in a heartbeat
  answer or pushed on the stream, stops the run; an unreachable control plane does not.
- Once a stream has worked, the SDK never falls back to the long poll. It redials, and each
  waiting slot sends `ready` again.
- A runner's slots share one wait before they try an unreachable control plane again
  (`reconnect` in `client.go`), so the runner tries once per step, not once per slot. Only an
  ask for a run waits for it. Heartbeats keep their ticker, and events and completions their
  `retry`.
- Cancelling a stream's context does not end an open bidi stream. Close both its sides
  (`CloseRequest`, `CloseResponse`).

## Tests

- `go test ./api/runner/v1` (unit)
- `go test ./api/runner/sdk/...` (contract). The SDK's own tests serve a fake control plane
  over a socket, and the example's test runs the conformance suite against it, in about 20
  seconds. `api/runner/conformance` has no tests of its own: the runners that pass it test it.
- `api/jidoka/v1` has no tests of its own. `go test ./internal/controlplane` (contract) covers
  it, and `buf lint` runs in `just generate`.
