# 0003: The public API is a protobuf contract served over Connect

*   **Status:** Accepted, amended by [0037](0037-no-mcp-server.md)
*   **Date:** 2026-12-05
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#72](https://github.com/LeonBerner/jidoka/issues/72)

## Context

[ADR 0001](0001-modular-monolith.md) says "one contract": `api/` defines the runner protocol
and the public API once. A generator writes the handlers, MCP tools and the TypeScript client
from it. Today that is only true of the runner protocol.

The public API is hand-written HTTP handlers in `internal/controlplane`, each with its own
JSON shapes, and a hand-written `fetch` wrapper in the web app. The same actions exist as
`/api/v1/tickets/*`, `/jidoka/jobs/*` and MCP tools. Nothing fails when a handler renames a
field that the web app reads. The screen breaks at run time. A table of `requireScope` calls in
`server.go` decides which role can call a route, away from the route's types.

## Decision

Define the API in protobuf and serve it with Connect.

- **Where it lives.** One [buf](https://buf.build) module rooted at `api/`. Each service is
  `api/jidoka/v1/<service>.proto` in the proto package `jidoka.v1`. `api/runner/v1` stays
  plain Go until the runner protocol moves to the same contract.
- **What is generated.** `buf generate` writes the Go messages next to the protos, the
  Connect handler interfaces in `api/jidoka/v1/jidokav1connect`, and the TypeScript
  messages and service descriptors in `web/src/gen`. The repository
  holds the generated files, and CI fails when `scripts/generate.sh` (`just generate`)
  changes them. The Go plugins are `tool` directives in `go.mod`. Buf and the TypeScript
  plugin are devDependencies of the web package, so `npm ci` is the only install step.
- **Access is part of the contract.** Every method names the access it needs with the
  `(jidoka.v1.access)` option: `ACCESS_PUBLIC`, `ACCESS_READ`, `ACCESS_RUN` or
  `ACCESS_ADMIN`. One interceptor reads the option from the method's descriptor and applies
  the same scope rules that `requireScope` does. There is no per-route table to keep in step,
  and a Go test fails when a method has no `access`.
- **Where it is mounted.** The control plane mounts every service under `/api/`, so a
  procedure is at `/api/jidoka.v1.RunnerService/ListRunners`. The change that moves a
  procedure also deletes the REST route that it replaces
  ([ADR 0002](0002-no-backward-compatibility.md)). The runner wire routes, `/mcp`, the OAuth
  redirects and `/healthz` stay as they are.
- **Reads are GET.** The control plane also serves a method with
  `idempotency_level = NO_SIDE_EFFECTS` as a GET, and the web client uses it. Reads are
  therefore cacheable, and fixtures can key on the URL.
- **Writes are POST.** Connect refuses a GET for any other method. A cookie-authenticated
  request that changes state is therefore always a POST with a JSON body. A browser cannot
  send that cross-origin without a preflight. The CSRF check in front of the API stays.
- **Errors.** Handlers return Connect errors with a code, such as `not_found` or
  `failed_precondition`. The web client turns `unauthenticated` into the signed-out state.
- **Types.** Closed sets are enums, times are `google.protobuf.Timestamp`, and an integer
  that can pass 2^31 is an `int64` with `[jstype = JS_NUMBER]` so TypeScript sees a number.
- **MCP tools come from the contract.** `/mcp` offers a method that sets
  `(jidoka.v1.mcp_tool) = true` as an MCP tool. `protoc-gen-jidoka-mcp` writes the tool list
  (name, procedure, description and a JSON Schema of the request) into
  `api/jidoka/v1/jidokav1mcp`. `/mcp` runs each call as that procedure through the same
  handlers, so MCP has no actions of its own.
- **Curl still works.** Connect speaks plain HTTP and JSON. A read:

  ```sh
  curl -H "Authorization: Bearer $JIDOKA_TOKEN" \
    "http://127.0.0.1:7331/api/jidoka.v1.RunnerService/ListRunners?encoding=json&message=%7B%7D"
  ```

  A call that changes something is a POST with the request as the JSON body:

  ```sh
  curl -X POST -H "Authorization: Bearer $JIDOKA_TOKEN" -H "Content-Type: application/json" \
    -d '{"name": "old-laptop"}' \
    http://127.0.0.1:7331/api/jidoka.v1.RunnerService/RemoveRunner
  ```

## Alternatives considered

- **OpenAPI 3.1.** The most familiar format, but it has three problems. The Go generators lag
  behind 3.1. It has no streaming for the runner protocol's later bidirectional stream. It
  would be a second schema language beside the one that the runner protocol needs. Access
  rules would also live in vendor extensions that no tool checks.
- **Plain gRPC.** The same schema without HTTP and JSON, so curl and browsers need a proxy.
- **Hand-written handlers with shared types.** What exists now. Nothing links a Go struct to
  the TypeScript that reads it.

## Consequences

- A renamed field in a `.proto` file fails the web build, and the error names the field.
- Every route moves to the contract one service at a time, with its web screen. Each change
  deletes the REST routes that it replaces.
- A change to the API is a change to `api/jidoka/v1` first, then `just generate`.
- A new action is one method in a `.proto` file. To add the MCP tool, set `mcp_tool` on it.
- A user who scripts against the old REST routes has to move to the Connect procedures,
  which ADR 0002 allows.
