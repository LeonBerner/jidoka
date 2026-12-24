# api

The contracts: the public API that the web app, the CLI and MCP call, and the runner protocol.

## Owns

| Package | What it holds |
| --- | --- |
| `api/jidoka/v1` | The public API as protobuf ([ADR 0003](../docs/adr/0003-api-contract.md)). It holds the generated Go messages, the Connect handlers in `jidokav1connect` and the MCP tool list in `jidokav1mcp`. `just generate` also generates the TypeScript client in `internal/controlplane/web/src/gen` from it. |
| `api/events/v1` | The job event log: one plain Go struct per event type, and the stored record ([ADR 0007](../docs/adr/0007-job-event-log.md)). |
| `api/runner/v1` | The runner protocol in plain Go. It holds every payload between the control plane and runners. It also holds the rules that both sides apply, such as what a merge step is and which merge gate verdict allows a merge. Connect carries it with `runnerv1.Codec`, a JSON codec ([ADR 0015](../docs/adr/0015-runner-protocol-over-one-stream.md)). [docs/runner-protocol.md](../docs/runner-protocol.md) is its spec. Change the spec with the types. |
| `api/runner/sdk` | A runner's side of the protocol in Go. `Run` holds one stream (`stream.go`). When the control plane answers but a stream cannot reach it, `Run` holds a long poll (`longpoll.go`) instead. An `Executor` runs each run. Jidoka's runners in `internal/agentrunner` run on the SDK, and `sdk/example` is a small runner on it. |
| `api/runner/conformance` | The suite that every runner passes. `Run` plays a control plane for each case (`plane.go`). It checks what the runner sends against the spec (`conformance.go`). |

## Invariants

### The public API

- **Proto first.** A change to the public API starts in a `.proto` file. Run `just generate` and
  commit the output. Never edit `*.pb.go`, `jidokav1connect`, `jidokav1mcp` or the web client by
  hand. CI fails when the generated files differ.
- **Access on every method.** Every method sets `(jidoka.v1.access)`. A method without it is
  closed (`TestEveryMethodInTheContractStatesItsAccess` in `internal/controlplane`).
- **MCP tools.** A method with `(jidoka.v1.mcp_tool) = true` is an MCP tool. MCP has no actions of
  its own (`TestMCPToolListIsTheContract` in `internal/controlplane`).

### The runner protocol

- **Pinned payloads.** Every runner payload is pinned in `runner/v1/testdata/*.json`, with every
  field set (`TestEveryPayloadMatchesItsGoldenJSON`, `TestEveryWireTypeIsPinned`). To rewrite
  them, run `go test ./api/runner/v1 -update`. Then read the diff, because it is a change to the
  wire.
- **Few imports.** `api/runner/sdk` and `api/runner/conformance` import only `api/runner/v1`. The
  example imports only those two. A runner outside Jidoka can then use them
  (`TestImportsFollowTheDependencyRule`).
- **Few exported names.** The SDK exports `Run`, `Config`, `Executor`, `EventLog`,
  `OpenEventLog` and `RefreshToken`. Keep the rest unexported.
- **Spec, types and suite together.** The spec, the types and the suite change together. Each
  case of the suite quotes the sentence of [docs/runner-protocol.md](../docs/runner-protocol.md)
  that it checks. A rule that the suite checks is then one that the spec states.
- **Optional features.** A runner can leave out some features, such as warm workspaces. A case
  for such a feature runs only for a runner whose hello says that it offers the feature. For
  other runners, the case skips.
- **Every runner passes.** Every runner passes the suite: the example (`example_test.go`) and the
  local, Docker and Kubernetes runners (`TestProtocolConformance` in `internal/agentrunner`).
  Test a behavior of the protocol there, not in one runner's own tests
  ([ADR 0017](../docs/adr/0017-runner-sdk-and-conformance-suite.md)).

### The SDK

- **Reports outlive `Run`.** The SDK's report outlives a stopping `Run`. A Cancel from the
  control plane stops the run, whether it comes in a heartbeat answer or is pushed on the stream.
  An unreachable control plane does not stop the run.
- **Recovery.** `Config.Recover` runs before the first ask for a run. Its report goes the way of
  every other completion. A run that the control plane refuses for good counts as reported
  (`TestALostRunCountsAsReportedOnlyWhenTheControlPlaneAnswered`).
- **No fallback after a stream.** Once a stream worked, the SDK never falls back to the long
  poll. It redials, and each waiting slot sends `ready` again.
- **One wait for all slots.** A runner's slots share one wait before they try an unreachable
  control plane again (`reconnect` in `client.go`). The runner then tries once per step, not
  once per slot. Only an ask for a run waits for it.
- **Close both sides.** If you cancel a stream's context, an open bidi stream does not end. Close
  both its sides (`CloseRequest`, `CloseResponse`).

## Tests

- `go test ./api/runner/v1` (unit)
- `go test ./api/runner/sdk/...` (contract). The SDK's own tests serve a fake control plane over
  a socket. The example's test runs the conformance suite against that fake, in about ten
  seconds.
- `api/runner/conformance` has no tests of its own. The runners that pass it test it.
- `api/jidoka/v1` has no tests of its own. `go test ./internal/controlplane` (contract) covers
  it, and `buf lint` runs in `just generate`.
