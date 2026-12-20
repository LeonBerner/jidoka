# internal/tools

Code generators that `scripts/generate.sh` runs. They ship in no binary.

## Owns

- `internal/tools/sqlcshare`: makes each module's generated PostgreSQL package alias the types
  of the SQLite package. It also adds the compile-time check that one interface fits both
  ([ADR 0005](../../docs/adr/0005-typed-queries-with-sqlc.md)).
- `internal/tools/protoc-gen-jidoka-mcp`: the buf plugin that writes the MCP tool list,
  `api/jidoka/v1/jidokav1mcp`. It writes a tool for each method that sets the
  `(jidoka.v1.mcp_tool)` option.

## Invariants

- **Generated output.** What the tools write is generated code. After you change a tool, run
  `just generate` and commit the output. CI regenerates the code and fails on any difference.
- **sqlcshare does not guess.** sqlcshare fails on a struct that differs between the engines, or
  that only PostgreSQL has, because a guess would hide a schema difference. A second run changes
  nothing (`TestShareIsIdempotent`).
- **Tools come from the proto.** The MCP tool list is exactly the methods that set the option,
  and the control plane runs each tool as its procedure. Add a tool in the proto, never by hand.
- **No imports from `api/`.** protoc-gen-jidoka-mcp reads the option from the request itself, so
  it builds without the code that it generates. Keep it free of imports from `api/`.

## Tests

- `go test ./internal/tools/sqlcshare` (unit)
- protoc-gen-jidoka-mcp has no tests of its own. `go test ./internal/controlplane -run MCP`
  (contract) checks what it writes, in `TestMCPToolListIsTheContract`.
