# 0001: A modular monolith, hexagonal at the edges

*   **Status:** Superseded by [0032](0032-modules-around-one-job-core.md)
*   **Date:** 2026-12-05
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67)

## Context

Jidoka is one Go binary: the control plane, the runner daemon and the commands that steps
call inside a run. The control plane stores jobs in SQLite or PostgreSQL and never runs a step.
Runners dial out for work. That shape is right, and it is what CI systems such as GitHub
Actions and Buildkite converged on.

The inside does not scale as well:

- `internal/tickets` owns about 25 tables and most of the domain: jobs, runs, leases,
  identity, stats, automations and checkpoints. Most features change it.
- `tickets` decides part of a job's lifecycle and `engine` decides the rest. The states are
  plain strings.
- The same actions are written three times: `/api/v1/tickets/*`, `/jidoka/jobs/*` and MCP.
- The control plane imports the runner's execution package for its wire types, and the
  Forgejo adapter imports `sources`.

Every new feature touches several packages, and an agent needs most of the codebase in
context to change any of it.

## Decision

Keep one binary and one database, and organise the code by domain inside it. Phase A
of #67 ends at the layout below. Today's packages move there one issue at a time.

- **Modules by domain, not by layer.** Each module owns its tables, its state machine and
  a small Go interface. The target modules are:
  - **jobs:** jobs and their lifecycle, including gates and linked jobs
  - **runs:** runs, steps, leases and checkpoints
  - **factory:** pipelines, agents, automations and factory snapshots
  - **intake:** turning a request from any job source into one job, once
  - **identity:** users, sessions, invites, tokens and roles
  - **fleet:** runners, their labels and harnesses, and matching runs to them
  - **insights:** stats, the ledger and each job's figures, read through the jobs and runs stores

  Jidoka does not use folders named `domain/`, `application/` or `adapters/` that hold
  every feature.
- **A pure core.** Each lifecycle is a function `decide(state, event) → (state, effects)`
  with no I/O. Storage records what `decide` returned. It never decides.
- **Ports only at the edges.** An interface exists for an outside system or for something
  that varies: Forge, Tracker, Sandbox, Harness, Notifier, Orchestrator, Clock, Secrets.
  Stores are concrete and transaction-aware, not a generic repository port, because
  claiming a run and resolving a gate depend on transactions.
- **One contract.** `api/` defines the runner protocol and the public API once. Code
  generation makes the HTTP handlers, MCP tools and the TypeScript client from it.
- **The dependency rule.** Transports and adapters depend on the domain. The domain
  depends only on its own ports and the contract. The control plane and runners share only
  the contract, and only `cmd/jidoka` wires everything together. Today the two sides share a
  wider kernel (the runner protocol in `api/runner/v1`, the Forge port, agent files,
  configuration, GitHub App tokens and merge-gate logic). Later issues narrow it.

`internal/archtest` checks the dependency rule against the real import graph and
fails on any import that breaks it. It has no list of exceptions.

Later phases build on this one:

- **B:** an append-only event log.
- **C:** durable execution behind an Orchestrator port.
- **D:** separate control-plane roles with an open runner protocol.

Each phase keeps `jidoka start` on SQLite working.

## Alternatives considered

- **Clean or onion architecture.** The same idea with more layers. It adds mapping code
  and indirection without separating anything this design does not.
- **Vertical slices.** Each feature lives in one place, from handler to SQL. A slice is
  fast to add, but a job, its runs and its steps share one lifecycle. Every feature touches
  that lifecycle, so the slices would share most of their code anyway.
- **Separate services now.** An API service, a scheduler and runners as separate
  deployments. It costs every self-hoster a distributed system before there is load
  that needs one. Phase D keeps it possible as roles of the same binary.
- **A durable workflow engine now.** Temporal, Restate or DBOS would replace the
  hand-rolled waits and retries. If Jidoka chose one before the state machine is pure, the
  domain would depend on it. Phase C decides this with an ADR of its own.

## Consequences

- Most changes touch one module and the contract.
- `internal/tickets` is split up and deleted, and `ticket` and `preset` are renamed to
  `job` and `pipeline`.
- Generated code becomes part of the build, and CI fails when it is stale.
- A new import that breaks the rule fails `go test ./...`.
