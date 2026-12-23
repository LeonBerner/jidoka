# Architecture

Jidoka has one Go control plane and any number of runners. The control plane holds every job and
embeds a React web app written in TypeScript. The web app talks to the control plane through a
TypeScript client generated from the public API contract in `api/jidoka/v1`
([ADR 0003](docs/adr/0003-api-contract.md)). Runners dial out with the runner protocol in
`api/runner/v1`.

[GLOSSARY.md](GLOSSARY.md) defines every term on this page, such as job, run, step and runner.

## The parts

```mermaid
flowchart LR
    Assign[Web app, Run API, MCP] --> Intake
    Schedule[Automations & issue trackers] --> Intake
    Intake --> Store[(SQLite or PostgreSQL)]
    Store --> Engine[Job engine & PR Steward]
    Engine --> Queue[Run queue]
    Local[Local runner] -->|runner protocol stream| Queue
    Docker[Docker / gVisor runner] -->|runner protocol stream| Queue
    Kube[Kubernetes runner] -->|runner protocol stream| Queue
    Local --> Steps[Pipeline steps in an empty workspace]
    Docker --> Container[Hardened container / runsc per run]
    Kube --> Job[gVisor Job per run]
    Steps --> Forge[Forge: branch, PR, comments]
    Container --> Forge
    Job --> Forge
```

- **Control plane.** It stores jobs, runs, automations, users, tokens and pipelines in SQLite or
  PostgreSQL (`DATABASE_URL`). It never runs a step. Both database engines take their schema from
  one migration history in `internal/database/migrations/`
  ([ADR 0004](docs/adr/0004-schema-migrations.md)).
- **Runners.** Runners dial out to the control plane, so a runner behind a firewall needs no
  inbound route.
- **Web app.** Its pages are **Home**, **Jobs**, **Pipelines**, **Agents**, **Automations**,
  **Evals**, **Runners**, **Insights** and **Settings**.
- **Public site.** `site/` holds a static site, apart from the binary and the web app
  ([ADR 0030](docs/adr/0030-the-public-site-is-static-files.md)). GitHub Pages serves it at
  <https://leonberner.github.io/jidoka/>.
- **Live changes.** Edits to `config.yaml` or `factory/` apply live with `jidoka reload`.

## A job's life

A job passes through six stages. Each stage has one owner.

| Stage | Owner | What happens |
| --- | --- | --- |
| Intake | [`internal/sources`](internal/sources/AGENTS.md) | A request becomes a job |
| Decide | [`internal/jobs`](internal/jobs/AGENTS.md) | An event changes the job's state |
| Orchestrate | [`internal/engine`](internal/engine/AGENTS.md) | The job's workflow does what the job waits for |
| Run | A runner | The runner executes the steps |
| Ship | The merge gate run and the job's workflow | The merge gate run judges the pull request, and the workflow merges it |
| Tell | The engine | Jidoka tells the world outside about the job |

### Intake

Every job starts through `sources.Intake`. A request comes from the web app, the
[run API](docs/run-api.md), [MCP](docs/mcp.md), an automation, a linked trigger, an
[issue tracker](docs/trackers.md) or an eval. Each request has a source key, so a request that
comes twice starts one job.

### Decide

`jobs.Decide` is the only place where a job's state changes. It takes a job and an event, and
returns the next job and its effects, with no I/O. The jobs store appends the event to the job's
event log, and writes the effects in the same transaction
([ADR 0007](docs/adr/0007-job-event-log.md)).

[`internal/jobs/testdata/decide.golden`](internal/jobs/testdata/decide.golden) lists every state
against every event, including the moves that a job cannot make.

### Orchestrate

Each job is a DBOS workflow behind the `Orchestrator` port
([ADR 0013](docs/adr/0013-durable-execution-with-dbos.md)). The workflow's one step is
`Engine.Advance`. It does what the job waits for: it queues a run, times out a queued run or a
gate, or looks at the pull request.

### Run

A runner holds one Connect stream to the control plane, the
[runner protocol](docs/runner-protocol.md). It gets a run only when it has the labels, the
harnesses and the isolation that the pipeline needs. It runs the steps in order, in one
workspace. A 10-minute lease, which heartbeats renew, lets a lost runner's run move to another
runner ([Runners](docs/runners.md)).

### Ship

Some pipelines have a merge gate run, as the default pipeline does. In such a pipeline, the merge
gate run follows a run that ends with an open pull request. The merge gate run starts at the pull
request's head, in a fresh workspace
([ADR 0019](docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)).

The job's workflow then watches the pull request. It merges only when the project's `auto_merge`
is on, the merge gate approved the change as `low` risk, and every check passes. PR Steward queues
a fix run when a check fails, the branch conflicts, or a reviewer asks for changes on the pull
request ([PR Steward](docs/pr-steward.md)).

### Tell

Jidoka sends some things outside itself: a tracker update, an issue comment, the `notify.webhook`
post, trace spans and child jobs. Each is an `outbox` row. The jobs store writes the row with the
event that causes it, and the engine delivers it
([ADR 0010](docs/adr/0010-transactional-outbox.md)).

## Job states

| State | Meaning |
| --- | --- |
| `working` | A run is queued or running |
| `waiting` | Paused at a human approval gate, with a saved checkpoint. The runner slot is free until someone approves, denies or cancels the job, or the gate times out |
| `pr_ready` | A pull request is open, and no run is active |
| `done` | Finished, with no open pull request |
| `failed` | One of these: a step failed after its retries, Jidoka could not save a gate checkpoint, an automation hit a gate without a timeout, or the pipeline is gone. Also when no runner took its run within the queue timeout, or the runner was lost more often than its retries allow |
| `cancelled` | Someone cancelled or denied the job, or a gate timed out. Its pull request stays open |

## Forges

A forge is a code host, such as GitHub. The control plane reaches every forge object through the
`forge.Forge` interface in `internal/forge`. These objects are pull requests, checks, merges,
reviews, comments, labels, issues, step tokens and web links.

- **Repository names.** A `RepoRef` names a repository by host, owner and name. Jidoka stores it
  as `owner/name` on github.com, and as `host/owner/name` elsewhere. `forge.Forges` finds the
  forge for its host.
- **Steps.** Inside a run, steps reach the job's forge through `jidoka` commands: `checkout`,
  `push`, `pr open` and `merge`. These commands use `forge.Step`, the part of a forge for one pull
  request, with the step's own token.
- **Adapters.** GitHub's adapter is `internal/forge/github`, through `gh`. Forgejo's adapter is
  `internal/forge/forgejo`, through its REST API.
- **Forgejo servers.** `forges:` in `config.yaml` names each Forgejo. A run tells its runner the
  forge's kind and its API root.

## The leader and the roles

Several control-plane processes can share one database. Then a `leader_leases` table makes sure
that only one of them runs the job workflows and the background loops, during rolling deploys
too.

The process that holds the `control-plane` lease in `leader_leases` runs these:

- the job workflows
- the outbox worker
- the automation schedules
- the tracker pollers
- the pruning

Every other process serves the API, and wakes workflows through a DBOS client.
`jidoka start --role` runs one part of the control plane in a process
([ADR 0016](docs/adr/0016-control-plane-roles.md)).

## Packages

The move of the packages into domain modules is not finished
([ADR 0001](docs/adr/0001-modular-monolith.md)). Their imports must follow its dependency rule,
which `internal/archtest` checks.

```text
api/jidoka/v1          the public API as protobuf, with its generated Go messages, Connect handlers and MCP tool list (ADR 0003)
api/events/v1          the job event log: one body struct per event type and the stored record, with the versioning rules
api/runner/v1          the runner protocol: every payload between control plane and runners, and the rules both apply, such as what a merge step is
api/runner/sdk         a runner's side of the runner protocol in Go, which Jidoka's runners and the example runner in api/runner/sdk/example run on
api/runner/conformance the suite every runner passes: a scripted control plane that checks what a runner sends against the spec
internal/cli           CLI commands (init, start, reload, eval, runner, token, invite, user, factory, update, agent, ship, checkout, pr, lessons)
internal/config        YAML configuration loading and validation for control plane and runners
internal/jobs          a job's lifecycle as one pure state machine, Decide, with its golden table
internal/jobs/access   answers whether the forge lets whoever a job acts for have Jidoka write to a repository, for every path that makes Jidoka act, and which repositories a person may read
internal/jobs/store    owns the jobs table and what hangs off a job (its log, its append-only event log, the outbox of what it sends outside Jidoka, human touches, source cursors), recording what Decide returns; it owns the transactions that change a job and its runs together; its queries are generated by sqlc
internal/runs          a run's lifecycle as one pure state machine
internal/runs/store    owns the runs table and what a run saves (events, progress, stages, patch, checkpoint, the change it measured); the jobs store calls it inside the transactions that change a job and its run together
internal/insights      the stats Insights and Home show, the ledger, each job's figures and eval reports; owns no table and reads facts from the jobs store, the runs store and the scores store, joining them in Go
internal/lessons       lessons from corrections, pure: which corrections on a merged job count (Corrections) and what a lessons pass proposes (Plan)
internal/lessons/store owns the lessons, their evidence and the merged jobs a pass read, recording what Plan decides
internal/scores/store  owns the scores that scorer jobs gave merged changes, apart from the jobs that they are about
internal/traces        a job as one OpenTelemetry trace: the span model, derived span IDs and pure builders from stored facts (ADR 0011); its otlp package exports spans to an OTLP/HTTP collector
internal/metrics       the port modules record metrics through, with bounded labels; its prometheus package serves them in the Prometheus text format on a listener of their own
internal/database      opens SQLite or PostgreSQL, migrates the schema, and hands out the pool and transactions that each module's generated queries run on; it owns the leader leases and no module's tables
internal/identity      owns users, sessions, invites, API tokens and the state of a GitHub sign-in
internal/fleet         owns the runners: what each machine or cluster that asks for work last said about itself
internal/engine        the durable orchestrator (a DBOS workflow per job), run queue, leases, PR Steward, eval candidates, the lessons a lessons pass reads and records, and the worker that delivers the outbox (child jobs, messages on issues, the webhook, tracker updates, trace spans); turns what runners and forges report into events

internal/ship          merge-gate evaluation, check watcher, branch updates and merge handoff
internal/sources       schedules, the Linear tracker, the poller of every tracker and the single intake path
internal/forge         the Forge interface, RepoRef, neutral pull request, check, merge and error states
internal/forge/github  the GitHub forge, and GitHub's issues as a tracker, through the gh CLI with no shell (its internal/ghclient)
internal/forge/forgejo the Forgejo forge, and a Forgejo's issues as a tracker, through its REST API with the bot's token
internal/forge/labeltracker the Tracker of a forge's issues handed to Jidoka by a label, written once over a small port each adapter fills
internal/orchestrator  the Orchestrator interface: start, signal and cancel a job; the engine holds the built-in and the durable adapters
internal/tracker       the Tracker interface: what the intake needs from an issue tracker, and nothing else
internal/githubapp     short-lived tokens for one repository each, to work in it or only read it, and bot identity from a GitHub App
internal/forgeauth     a step's forge variables and credential helper, with one token for each repository the run may reach
internal/factory       loads pipelines, agents, prompts, scripts, skills, project overlays, automations and manifests; owns the saved automations, the projects added in the web app and the factory snapshots
internal/controlplane  HTTP routes, GitHub OAuth, 3-role RBAC, leader leases, MCP endpoint, live reload and embedded UI
internal/agentrunner   the runner daemon on api/runner/sdk, and the local, Docker and Kubernetes executors
internal/dockerrunner  hardened Docker / gVisor container execution and live event streaming
internal/egress        the proxy that keeps credentials out of steps and fills them in for the hosts each is bound to, and the Kubernetes install's egress proxy
internal/kuberunner    gVisor Jobs, live event streaming and in-Job sandbox
internal/runner        workspaces, steps, process supervision and the event log
internal/sandbox       the Seatbelt and bubblewrap sandboxes a local runner can confine its steps with
internal/harness       agent files, Claude Code, Codex, Pi and agy commands and stream formatters, and the ACP client
internal/triggers      cron schedule parsing
internal/updater       self-update from GitHub releases
internal/archtest      the dependency rule, checked against the import graph, and the rules that keep the code cheap to read: vocabulary, file size, module guides, test tiers and portable skills
internal/fakegh        a fake gh command for tests
internal/fakeforgejo   a fake Forgejo REST API for tests, optionally backed by a local Git remote
internal/splittest     runs a package's tests in several processes of its test binary, for tests that change the environment
```

## More to read

- [Factory](docs/factory.md) and [Pipelines](docs/pipelines.md): pipelines, agents, inputs and
  retries.
- [Gates](docs/gates.md), [Linked jobs](docs/linked-jobs.md) and [Merging](docs/merging.md):
  approvals, triggers and the merge gate.
- [Runners](docs/runners.md) and [Credentials](docs/credentials.md): where steps run, and what
  they can reach.
- [Configuration](docs/configuration.md): every setting in `config.yaml` and `runner.yaml`.
- [SECURITY.md](SECURITY.md): what a step can do.
