# 0032: Modules around one job core

*   **Status:** Accepted
*   **Date:** 2026-12-23
*   **Epic:** [#671](https://github.com/LeonBerner/jidoka/issues/671)
*   **Supersedes:** [ADR 0001](0001-modular-monolith.md)

## Context

ADR 0001 expected that most changes touch one module and the contract. That did not happen.
`scripts/measure_spread.py` counts what each merged feature touched. The table shows the 103 features
from 2026-12-10 to 2026-12-23. The second layout is the one below, replayed on the same commits.

| | Median | Mean | 90th percentile |
| --- | --- | --- | --- |
| Production files | 13 | 17.0 | 32 |
| Modules, where each folder is a module | 5 | 6.7 | 14 |
| Modules in the layout below | 4 | 4.4 | 8 |

A production file is a hand-written Go, SQL, proto or TypeScript file that is not a test, a fake or a
tool.

The table also says that a move of the code is not enough. A feature stays at 13 files. Many of those
files copy one type from layer to layer, so the copies must go before the code moves.

The engine is where most features meet. It holds the workflow of a job, the pull request watch, the
queue and the leases in one struct. The workflow code and the pull request code refer to each other 38
times.

## Decision

Keep one binary, one database and one contract in `api/`. Group the code around one core that owns the
life of a job.

| Module | What it holds |
| --- | --- |
| `workflow` | What a job does next, the results of runs, and the outbox |
| `shipping` | The pull request watch, PR Steward and the merge policy |
| `dispatch` | The queue, the leases, and the match of runs to runners |
| `job` | The pure rules in `job/decide`, the store with its migrations, access and linked jobs |
| `factory` | Pipelines, agents, live settings and projects |
| `intake` | The one path that creates a job, and the issue trackers |
| `automations`, `evals`, `insights` | One feature each |
| `runner` | The daemon, a run, the executors, the harnesses, the sandboxes and the egress proxy |
| `step` | The commands inside a step, and the files that they share with the control plane in `step/contract` |
| `server` | HTTP, sign-in, people and the list of runners |
| `cli` | The commands of an operator |
| `forge` | The `Forge` port, GitHub and Forgejo |
| `platform` | The database connection, metrics and the updater |

These 15 modules and `testkit` are the folders of `internal/`. `testkit` holds the fakes, the shared
suites and the import rules. `api/` and `cmd/jidoka` stay where they are, and the web app moves to
`web/`. [`scripts/target-layout.txt`](../../scripts/target-layout.txt) maps each file of today to its
module.

### Rules

1. `job/decide` does no I/O.
2. The core calls downward only: `workflow`, then `shipping` and `dispatch`, then `job`, then
   `factory`. `shipping` and `dispatch` do not import each other.
3. A feature (`automations`, `evals`, `insights`) may use the core. The core never imports a feature.
4. Runner code and control plane code never import each other. They share `api`, `forge` and
   `step/contract`.
5. `server` and `cli` translate requests. They decide nothing.

`internal/archtest` checks the imports, with no list of exceptions. Until a module moves, its rules
name the packages of today. The pull request that moves a module changes them.

### Why `workflow` is on top

The workflow asks the pull request code what to do, and the pull request code reads the settings of the
workflow and wakes its jobs. If the workflow were a part of `job`, then `job` would call `shipping`,
and `shipping` would write through `job`. That is a loop.

On top, `workflow` calls the other three, and none of them calls it. 17 of the 38 references only read
a setting or a forge. They end when `factory` owns the live settings. The two calls that then still
point up wake linked jobs. `shipping` will return its answer instead, and `workflow` will wake them.

### What stays from ADR 0001

- **A pure core.** A lifecycle is a function from a state and an event to a state and effects. The
  store records what it returned.
- **Ports only at the edges.** An interface exists for an outside system, or for something that varies.
  Stores are concrete and know their transactions.
- **No folders by layer.** No folder with a name such as `domain/` or `adapters/` holds every feature.

## Alternatives considered

- **A rewrite from an empty repository.** Many security rules live in small details, such as how a
  token is handled or a process is stopped. Few tests work from outside their package, so few would
  carry over.
- **Only tidy the packages of today.** The copied types stay, and so do the many small modules.
- **One folder for each feature.** Most features change the lifecycle of the same job. Only evals,
  automations and insights are far enough from it.

## Consequences

- The work removes features and copied types first, and moves code after that. Before the core moves,
  the script measures again, and that result decides whether the move goes on.
- The target is a median feature of about 8 production files.
- Two layouts exist side by side during the move. `ARCHITECTURE.md` describes the one on disk.
- A module that gets a new path needs a line in `scripts/target-layout.txt`. The script stops at a file
  that no line names.
