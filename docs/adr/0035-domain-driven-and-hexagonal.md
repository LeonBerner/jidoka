# 0035: Domain-driven design and hexagonal architecture are the core principles

*   **Status:** Accepted. Adds to [0032](0032-modules-around-one-job-core.md), and amends two
    decisions: a store is an adapter behind a port (0032), and only one feature knows about traces
    ([0011](0011-job-traces-from-the-outbox.md))
*   **Date:** 2026-12-24
*   **Epic:** [#727](https://github.com/LeonBerner/jidoka/issues/727)

## Context

[ADR 0032](0032-modules-around-one-job-core.md) names 15 modules and says which may import which. It
does not say what a module owns. [ADR 0001](0001-modular-monolith.md) said that each module owns its
tables and its state machine, and ADR 0032 superseded it without that rule.

Domain-driven design and hexagonal architecture ask for these limits. Seven of them are open in the
code of today:

- **Words.** The glossary says that a workflow is the DBOS workflow of a job. ADR 0032 uses the word
  for a module that stays after DBOS goes. The glossary does not name `dispatch` or `shipping` as a
  part of Jidoka.
- **Types.** `internal/jobs` holds the rules of a job, and it imports `api/runner/v1` and
  `api/events/v1`. A change of the wire can therefore change the rules.
- **The pull request watch.** A job keeps it as JSON text. The engine reads that text, and so does
  the handler that lists jobs.
- **Data.** One package reads and writes each table today. No rule keeps it that way when evals,
  automations and insights get queries of their own.
- **OpenTelemetry.** Only `internal/traces/otlp` imports the OpenTelemetry library. But the rules of
  a job return a `Trace` effect, and the engine makes the spans. The epic puts `internal/traces` in
  the feature `insights`, and the core sends the spans. The core must not import a feature.
- **Storage.** ADR 0032 keeps the stores concrete, so the core depends on SQL. The engine calls 42
  methods of the jobs store, and uses names from that package in 165 places.
- **Layers.** General code sits inside the modules that use it, so nobody can test or reuse it
  alone. 13 packages import `internal/config`. Six of them need only one or two small helpers from
  it, such as `NormalizeLabels`.

## Decision

Two principles decide where code goes:

- **Domain-driven design.** A module is a bounded context. Inside it, each word has one meaning and
  each rule has one home.
- **Hexagonal architecture.** The core is inside. It says what it needs in ports. Everything
  outside, such as HTTP, a database, a forge or a runner, is an adapter. An adapter depends on the
  core, and the core never depends on an adapter.

When another rule and these principles disagree, change the other rule in a new record.

### What each module owns

| Module | What it decides | Tables that only it reads and writes |
| --- | --- | --- |
| `job` | The states of a job and its runs, who may have Jidoka read or write, and the order of linked jobs | `jobs`, `job_events`, `job_entries`, `human_touches`, `outbox`, `runs` and each `run_*` table |
| `shipping` | When a pull request merges, and when PR Steward runs | None. It keeps its watch on the job |
| `dispatch` | Which runner gets which run, and what the run may read | None. It claims runs through `job` |
| `workflow` | What a job does next | None. It delivers the outbox through `job` |
| `factory` | Which pipelines, agents and settings are valid and live | `factory_snapshots`, `projects` |
| `intake` | Whether a request becomes a job | `source_cursors`, `tracker_label_names` |
| `automations` | When a saved job starts | `automations` |
| `evals`, `insights` | What the figures of past jobs say | None. They read through `job` |
| `traces` | What a trace of a job shows, and where it goes | None. It reads through `job` |
| `server` | Who a person is, what their role allows, and which runners exist | `users`, `invites`, `sessions`, `tokens`, `auth_state`, `oauth_transactions`, `sign_in_limits`, `forge_accounts`, `runners` |
| `platform` | Nothing about jobs | `leader_leases` |

`runner`, `step`, `cli` and `forge` own no table. `traces` is a new module, so ADR 0032 now has 16.

### Rules

These rules add to the five of ADR 0032.

**Rule 1. One word, one meaning.** The pull request that adds a module also adds its name to [the
glossary](../../GLOSSARY.md). It also changes each entry that uses the word in another way.

**Rule 2. The rules have types of their own.** In the end, `job/decide` imports nothing from `api/`.
The code that reads a request or a row converts it once. The rules do not follow this yet.
`jobs.Decide` returns the event bodies of `api/events/v1`, and it uses the report, the budget and the
outcomes of `api/runner/v1`.

**Rule 3. A job and its runs change together.** They are one aggregate. A change goes through
`job/decide`, in one transaction of the job store that locks the job. Other modules hold the ID of a
job, or a copy that they only read.

**Rule 4. One owner for each table.** Only the owner has SQL for a table. Another module calls a
function of the owner. The migrations stay one history ([ADR 0004](0004-schema-migrations.md)), so
the folder of a migration does not name an owner.

**Rule 5. Only `shipping` reads the watch.** The job keeps the watch as a value and does not look
inside. `shipping` has the type, and functions for what others ask, such as whether a job waits for
its checks.

**Rule 6. People and runners are packages of their own in `server`.** `identity` and `fleet` hold
their rules. A handler calls them, so rule 5 of ADR 0032 still holds.

**Rule 7. Only `platform/otlp` imports OpenTelemetry.** It sends spans and knows nothing about jobs.
`traces` turns a job into spans. It is a feature, so the core never imports it.

`job/decide` has no word for a trace. The job keeps the trace ID as a value and does not look
inside. The outbox says that a run or a job ended, and `traces` makes the spans from that.
`workflow` and `dispatch` each have a small port for it, and `server` connects them.

### Layers

Dependencies point to the core. The building blocks are below everything.

| Layer | Modules | What it may know |
| --- | --- | --- |
| Adapters that call the core | `server`, `cli`, and the pollers of the trackers | The public functions of the core and the features. `server` also reads the settings and connects the parts |
| Features | `automations`, `evals`, `insights`, `traces` | The core, through its public functions |
| Core | `workflow`, `shipping`, `dispatch`, `intake`, `job`, `factory` | Its own ports, and never an adapter |
| Adapters that the core calls | The stores, GitHub, Forgejo and Linear | The port that it fills, and the types of the core in it |
| Runner | `runner`, `step` | The protocol. Its executors, sandboxes and egress proxy are adapters too |
| Building blocks | `platform` | Nothing of Jidoka |

**Rule 8. A store is an adapter.** `job` has the types of a job and its runs. `job/store` has the
SQL, and turns rows into those types. Each module of the core names the few steps that it needs in a
port of its own.

A step of a port is one change in the words of the domain, such as "complete a run", and one
transaction. The store calls `job/decide` inside that transaction, so the locks stay in one place. A
port has no general `Save` or `Find`.

**Rule 9. A building block stands alone.** Each package of `platform` imports nothing else from
Jidoka. It has its own types and its own tests. Another Go project could copy the folder and use it.

**Rule 10. Settings come in as values.** A building block, an adapter or a store gets the options
that it needs. It does not import the code that reads `config.yaml`.

These are the building blocks:

| Package | What it does | Where the code is today |
| --- | --- | --- |
| `platform/database` | Opens a database and applies the migrations that it gets | `internal/database`, with two helpers of `config` |
| `platform/leader` | Runs work in one process at a time, with a lease | `internal/controlplane/leader.go` and `internal/database/leases.go` |
| `platform/outbox` | Claims rows, sends them, and tries again later. Each sender plugs in | `internal/engine/outbox.go`, mixed with the senders |
| `platform/mask` | Hides secrets in text, with every pattern in one place | `api/runner/v1/secrets.go`, with two more patterns in `ship` and the GitHub adapter |
| `platform/otlp` | Sends spans to a collector | `internal/traces/otlp` |
| `platform/cron` | Says when a schedule is due | `internal/triggers` |
| `platform/textdiff` | Shows how two texts differ | `internal/factory/diff.go` |
| `platform/metrics`, `platform/updater` | As today | `internal/metrics`, `internal/updater` |

`runner/egress` and `runner/sandbox` also stand alone. They stay in `runner`, because only a runner
uses them.

### How modules talk to the outside

| Between | How |
| --- | --- |
| The control plane and a runner | The protocol in `api/runner/v1` is the shared language. Each side converts it at its edge |
| The control plane and the web app, the CLI or an agent | The contract in `api/jidoka/v1` |
| Jidoka and a forge or a tracker | A port in Jidoka's words. An adapter translates, so no word of GitHub or Linear gets into a rule |
| A step and the control plane | `step/contract` is a small shared kernel. A change to it needs both sides |

## Alternatives considered

- **Concrete stores in the core, as ADR 0032 said.** This saves the ports. But then each rule of the
  engine needs a database in its tests, and a change of a row reaches the workflow.
- **Folders by layer, such as `domain/` and `adapters/`.** ADR 0001 and ADR 0032 refused them, and
  this record agrees. The import rules hold the layers. A folder is a module of the domain.
- **Wire types in the rules.** This saves a few conversions, and ADR 0001 allowed it. But a field of
  the protocol then changes for the runner and for the rules at the same time.
- **A table of its own for the watch.** The watch and the state of the job change in one
  transaction, so a second table adds a lock and gives nothing.
- **Traces in `insights` or in `platform`.** `insights` answers questions of a person, and the core
  would import it. `platform` knows nothing about jobs, and a trace is made of jobs and runs.
- **One package for shared helpers.** A package such as `utils` gets a bit of everything, and each
  module then depends on it. A building block has one job and a name for it.
- **Types of its own for every layer.** The epic removes copied types, because they make a feature
  large. So only the building blocks and `job/decide` have types of their own. The harnesses keep
  the types of the runner protocol.
- **Public packages in `pkg/`.** Nobody outside Jidoka uses these packages, and a public package is
  a promise.
- **The OpenTelemetry API in each module.** ADR 0011 refused live spans, because a job is longer
  than a process.
- **A module for people.** ADR 0032 has 15 modules. A package inside `server` gives the same limit.

## Consequences

- To follow rule 2, `job/decide` needs types for the budget, the report and the cost of a run, and the
  store must convert the events. Each is one conversion, not a copy in every layer. No part of the
  epic does this now.
- The parts of the epic that move code also apply these rules. #744 applies rules 3 and 4, and rule
  8 for the engine. #745 applies rule 5, and #750 moves the table of the automations. #746 adds the two
  ports of rule 7, and #750 moves the traces.
- Metrics stay in `platform`, behind the port of [ADR
  0029](0029-metrics-are-scraped-from-a-listener-of-their-own.md). They use Prometheus, and not
  OpenTelemetry.
- The ports cost some code. #743 still measures before the core moves, and #744 then moves the store
  behind its ports.
- `internal/archtest` holds rule 9 now for `egress`, `sandbox`, `triggers` and `updater`. They stand
  alone today. Each other building block gets the rule when it moves.
- The engine names what it needs of the jobs store in one port, `engine.Store`. A split of the
  engine also splits the port. `sources`, `insights` and the control plane still use the store itself,
  and the engine still uses the stores of `factory` and `fleet`.
- `source_cursors` and `tracker_label_names` leave the job store when `sources` becomes `intake`.
- `internal/archtest` holds rule 10 now. Only `cli` and the control plane import `internal/config`, and
  only `cli` imports `internal/runnerconfig`. Each other part has the type and the rules of its settings.
- Until then, the code of today breaks rules 2, 5, 7, 8 and 9. `internal/archtest` checks a rule
  from the pull request that makes it true.
