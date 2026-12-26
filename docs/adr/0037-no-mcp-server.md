# 0037: Jidoka has no MCP server

*   **Status:** Accepted. Amends [0003](0003-api-contract.md),
    [0016](0016-control-plane-roles.md) and
    [0027](0027-the-forge-decides-who-may-read-a-repositorys-jobs.md): the control plane serves no
    MCP tools
*   **Date:** 2026-12-26

## Context

[ADR 0003](0003-api-contract.md) gave Jidoka an MCP server at `POST /mcp`. A generator wrote its
tool list from the methods of `api/jidoka/v1` that set the `mcp_tool` option. A bot or an assistant
used the tools to start, read and decide jobs.

The server had a cost:

- **Code.** The handler, a generator, a proto option, a job source and a card in the web app
  existed only for MCP. Each change of the API also changed the tool list, its test and its guide.
- **Timing.** The product is in a redesign. Each part that stays must change with it.
- **Use.** For a developer tool, an MCP server costs more to use than a command line. An agent
  loads every tool definition into its context, and a person cannot run a tool by hand.
- **No second action.** Each tool ran a procedure of the run API, so the run API can do all that
  the tools did.

Jidoka has no users, so nothing depends on the endpoint
([ADR 0002](0002-no-backward-compatibility.md)).

## Decision

- **No MCP server.** Jidoka removes `POST /mcp`, the `mcp_tool` option, the generator
  `protoc-gen-jidoka-mcp`, the package `jidokav1mcp`, the job source `mcp` and the guide.
- **The run API replaces it now.** A bot calls the same procedures over Connect with its token.
- **A CLI is the plan.** Jidoka will give an agent a `jidoka` CLI whose commands print JSON with
  `--json`, and an agent skill that says how to use it. Neither exists yet. Today only
  `jidoka blame` has `--json`.
- **The tokens stay.** The `run` and `read` scopes limit a token on the run API, as before.

This decision is not about the MCP servers that an agent in a step uses. The harnesses still name
those tool calls, and the push guard still watches `.mcp.json`.

## Consequences

- The API contract makes the Go messages, the Connect handlers and the TypeScript client, and
  nothing else.
- A job that a bot starts has the source `api`.
- A bot that used MCP must call the run API.
- The `api` role of the control plane does not serve `/mcp`.
- Until the CLI covers what the tools did, an agent has no tool list to find the actions in.
