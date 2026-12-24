# 0035: Each module owns its words, its rules and its data

*   **Status:** Accepted. Adds to [0032](0032-modules-around-one-job-core.md), and amends
    [0011](0011-job-traces-from-the-outbox.md): which code knows about traces
*   **Date:** 2026-12-24
*   **Epic:** [#727](https://github.com/LeonBerner/jidoka/issues/727)

## Context

[ADR 0032](0032-modules-around-one-job-core.md) names 15 modules and says which may import which. It
does not say what a module owns. [ADR 0001](0001-modular-monolith.md) said that each module owns its
tables and its state machine, and ADR 0032 superseded it without that rule.

Domain-driven design asks for these limits. Five of them are open in the code of today:

- **Words.** The glossary says that a workflow is the DBOS workflow of a job. ADR 0032 uses the word
  for a module that stays after DBOS goes. The glossary does not name `dispatch` or `shipping` as a
  part of Jidoka.
- **Types.** `internal/jobs` holds the rules of a job, and it imports `api/runner/v1` and
  `api/events/v1`. A change of the wire can therefore change the rules.
- **The pull request watch.** A job keeps it as JSON text. The engine reads that text, and so does the
  handler that lists jobs.
- **Data.** One package reads and writes each table today. No rule keeps it that way when evals,
  automations and insights get queries of their own.
- **OpenTelemetry.** Only `internal/traces/otlp` imports the OpenTelemetry library. But the rules of a
  job return a `Trace` effect, and the engine makes the spans. The epic puts `internal/traces` in the
  feature `insights`, and the core sends the spans. The core must not import a feature.

## Decision

A module is a bounded context: inside it, each word has one meaning and each rule has one home.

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

**Rule 2. The rules have types of their own.** `job/decide` imports nothing from `api/`. The code
that reads a request or a row converts it once.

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

**Rule 7. Only `traces` knows OpenTelemetry.** Spans, span IDs, the `traceparent` and OTLP stay
inside it. It is a feature, so the core never imports it. `job/decide` has no word for a trace. The
job keeps the trace ID as a value and does not look inside.

The outbox says that a run or a job ended, and `traces` makes the spans from that. `workflow` and
`dispatch` each have a small port for it, and `server` connects them.

### How modules talk to the outside

| Between | How |
| --- | --- |
| The control plane and a runner | The protocol in `api/runner/v1` is the shared language. Each side converts it at its edge |
| The control plane and the web app, the CLI or an agent | The contract in `api/jidoka/v1` |
| Jidoka and a forge or a tracker | A port in Jidoka's words. An adapter translates, so no word of GitHub or Linear gets into a rule |
| A step and the control plane | `step/contract` is a small shared kernel. A change to it needs both sides |

## Alternatives considered

- **Folders by layer, such as `domain/` and `adapters/`.** ADR 0001 and ADR 0032 refused them. A
  change to one rule would touch each layer.
- **Wire types in the rules.** This saves a few conversions, and ADR 0001 allowed it. But a field of
  the protocol then changes for the runner and for the rules at the same time.
- **A table of its own for the watch.** The watch and the state of the job change in one transaction,
  so a second table adds a lock and gives nothing.
- **Traces in `insights` or in `platform`.** `insights` answers questions of a person, and the core
  would import it. `platform` knows nothing about jobs, and a trace is made of jobs and runs.
- **The OpenTelemetry API in each module.** ADR 0011 refused live spans, because a job is longer than a
  process.
- **A module for people.** ADR 0032 has 15 modules. A package inside `server` gives the same limit.

## Consequences

- `job/decide` gets types for the budget and the cost of a run, and the store converts the events.
  Each is one conversion, not a copy in every layer.
- The parts of the epic that move code also apply these rules. #744 applies rules 2, 3 and 4, #745
  applies rule 5, and #750 moves the table of the automations. #746 adds the two ports of rule 7, and
  #750 moves the traces.
- Metrics stay in `platform`, behind the port of
  [ADR 0029](0029-metrics-are-scraped-from-a-listener-of-their-own.md). They use Prometheus, and not
  OpenTelemetry.
- `source_cursors` and `tracker_label_names` leave the job store when `sources` becomes `intake`.
- Until then, the code of today breaks rules 2, 5 and 7. `internal/archtest` checks a rule from the pull
  request that makes it true.
