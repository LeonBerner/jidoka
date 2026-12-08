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

## Tests

- `go test ./api/runner/v1` (unit)
- `api/jidoka/v1` has no tests of its own. `go test ./internal/controlplane` (contract) covers
  it, and `buf lint` runs in `just generate`.
