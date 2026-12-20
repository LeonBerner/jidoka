# Architecture

Jidoka has one Go control plane with an embedded React UI written in TypeScript, and any number of runners. The UI talks
to the control plane through a TypeScript client generated from the public API contract in
`api/jidoka/v1` ([ADR 0003](docs/adr/0003-api-contract.md)); runners dial out with the runner
protocol in `api/runner/v1`.

## Words we use

[GLOSSARY.md](GLOSSARY.md) defines every term. The ones this page relies on:

- **Job:** one piece of work with one pipeline and one branch (`jidoka/<job id>`).
- **Run:** one attempt to execute a job on a runner, from the first step to the last or to a
  gate. A job can have more than one run when it is retried, rerun, replied to, or resumed.
- **Step:** one entry in a pipeline (a shell command, an agent, a gate or a trigger), run in
  order during a run.
- **Runner:** a daemon that asks the control plane for runs and executes their steps.
- **Forge:** a code host, such as GitHub. The control plane reaches every pull request, check,
  merge, review, comment, label, issue, step token and web link through the `forge.Forge`
  interface (`internal/forge`). A repository is named by a `RepoRef` (host, owner, name),
  stored as `owner/name` on github.com and `host/owner/name` elsewhere, and `forge.Forges`
  finds the forge for its host. Inside a run, steps reach the job's forge through `jidoka`
  commands (`checkout`, `push`, `pr open`, `merge`), which use `forge.Step`, the per-pull-request
  part of a forge, with the step's own token. The adapters are GitHub (`internal/forge/github`,
  through `gh`) and Forgejo (`internal/forge/forgejo`, its REST API); `forges:` in `config.yaml`
  names each Forgejo, and a run tells its runner the forge's kind and API root.

## Control plane and UI

The control plane stores jobs, runs, automations, users, tokens, and pipelines in SQLite or
PostgreSQL (`DATABASE_URL`). It never runs a step. Runners dial out to the control plane, so a
runner behind a firewall needs no inbound route. When several control-plane processes share one
database, a `leader_leases` table ensures only one of them runs the job workflows and the
background loops, during rolling deploys too (see [The leader and the roles](#the-leader-and-the-roles)).
Both engines take their schema from one migration history in `internal/database/migrations/`
([ADR 0004](docs/adr/0004-schema-migrations.md)).

The web app's pages are **Home**, **Jobs**, **Pipelines**, **Agents**, **Automations**,
**Evals**, **Runners**, **Insights** and **Settings**. Edits to `config.yaml` or `factory/` apply live with `jidoka reload`.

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
    E2B[E2B runner] -->|runner protocol stream| Queue
    Local --> Steps[Pipeline steps in an empty workspace]
    Docker --> Container[Hardened container / runsc per run]
    Kube --> Job[gVisor Job per run]
    E2B --> MicroVM[E2B microVM per run]
    Steps --> Forge[Forge: branch, PR, comments]
    Container --> Forge
    Job --> Forge
    MicroVM --> Forge
```

## A job's life

1. **Intake.** Every job starts through `sources.Intake`: the web app, the [run API](docs/run-api.md),
   [MCP](docs/mcp.md), an automation, a linked trigger, an [issue tracker](docs/trackers.md) or an
   eval. Each request has a source key, so sending it twice starts one job
   ([`internal/sources`](internal/sources/AGENTS.md)).
2. **Decide.** `jobs.Decide` is the only place a job's state changes. It takes a job and an
   event and returns the next job and its effects, with no I/O. The jobs store appends the event
   to the job's event log and writes the effects in one transaction
   ([`internal/jobs`](internal/jobs/AGENTS.md), [ADR 0007](docs/adr/0007-job-event-log.md)).
3. **Orchestrate.** Each job is a DBOS workflow behind the `Orchestrator` port
   ([ADR 0013](docs/adr/0013-durable-execution-with-dbos.md)). Its one step, `Engine.Advance`,
   does what the job waits for: queue a run, time out a queued run or a gate, or look at the pull
   request ([`internal/engine`](internal/engine/AGENTS.md)).
4. **Run.** A runner holds one Connect stream to the control plane, the
   [runner protocol](docs/runner-protocol.md), and gets a run only when it has the labels,
   harnesses and isolation the pipeline needs. It runs the steps in order in one workspace, and
   a 10-minute lease renewed by heartbeats lets a lost runner's run move to another
   ([Runners](docs/runners.md)).
5. **Ship.** In a pipeline with a merge gate run, such as the default, a run that ends with an
   open pull request is followed by the merge gate run, at the pull request's head in a fresh
   workspace ([ADR 0019](docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)). The job's
   workflow then watches the pull request. It merges only when the project's `auto_merge` is on, the
   merge gate approved the change as `low` risk and every check passes. **PR Steward** queues a
   fix run when a check fails, the branch conflicts or a reviewer asks for changes on the pull
   request ([Factory files](docs/factory.md#pr-steward)).
6. **Tell.** What Jidoka sends outside itself (a tracker update, an issue comment, the
   `notify.webhook` post, trace spans, a child job) is an `outbox` row written with the event
   that causes it, and the engine delivers it
   ([ADR 0010](docs/adr/0010-transactional-outbox.md)).

| State | Meaning |
| --- | --- |
| `working` | A run is queued or running |
| `waiting` | Paused at a human approval gate with a saved checkpoint; runner slot is free until approved, denied, cancelled, or timed out |
| `pr_ready` | A pull request is open and no run is active |
| `done` | Finished with no open pull request |
| `failed` | A step failed after its retries, a gate checkpoint could not be saved, an automation hit a gate without a timeout, the pipeline is gone, no runner took its run within the queue timeout, or the runner was lost once more than its retries allow |
| `cancelled` | Someone cancelled or denied the job, or a gate timed out. Its pull request stays open |

[`internal/jobs/testdata/decide.golden`](internal/jobs/testdata/decide.golden) lists every
state against every event, including the moves a job cannot make.

## The leader and the roles

When several control-plane processes share one database, the one that holds the
`control-plane` lease in `leader_leases` runs the job workflows, the outbox worker, the
automation schedules, the tracker pollers and the pruning. Every other process serves the API
and wakes workflows through a DBOS client. `jidoka start --role` runs one part of the control
plane in a process ([ADR 0016](docs/adr/0016-control-plane-roles.md)).

## Where to read more

- [Factory files](docs/factory.md): pipelines, agents, gates, triggers, retries and the merge gate.
- [Runners](docs/runners.md) and [Credentials](docs/credentials.md): where steps run and what
  they can reach.
- [Configuration](docs/configuration.md): every setting in `config.yaml` and `runner.yaml`.
- [SECURITY.md](SECURITY.md): what a step can do.

## Packages

The packages are being regrouped into domain modules ([ADR 0001](docs/adr/0001-modular-monolith.md)).
Their imports must follow its dependency rule, which `internal/archtest` checks.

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
internal/insights      the stats Insights and Home show, the ledger, each job's figures and eval reports; owns no table and reads facts from the jobs store and the runs store, joining them in Go
internal/lessons       lessons from corrections, pure: which corrections on a merged job count (Corrections) and what a lessons pass proposes (Plan)
internal/lessons/store owns the lessons, their evidence and the merged jobs a pass read, recording what Plan decides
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
internal/agentrunner   the runner daemon on api/runner/sdk, and the local, Docker, Kubernetes and E2B executors
internal/dockerrunner  hardened Docker / gVisor container execution and live event streaming
internal/egress        the proxy that keeps credentials out of steps and fills them in for the hosts each is bound to, and the Kubernetes install's egress proxy
internal/kuberunner    gVisor Jobs, live event streaming and in-Job sandbox
internal/e2brunner     an E2B sandbox per run over E2B's HTTP API, live event streaming and the in-sandbox run
internal/runner        workspaces, steps, process supervision and the event log
internal/sandbox       the Seatbelt and bubblewrap sandboxes a local runner can confine its steps with
internal/harness       agent files, Claude Code, Codex, Pi and agy commands and stream formatters, and the ACP client
internal/triggers      cron schedule parsing
internal/updater       self-update from GitHub releases
internal/archtest      the dependency rule, checked against the import graph, and the rules that keep the code cheap to read: vocabulary, file size, module guides, test tiers and portable skills
internal/fakegh        a fake gh command for tests
internal/fakeforgejo   a fake Forgejo REST API for tests, optionally backed by a local Git remote
internal/fakee2b       a fake E2B control API and envd for tests, which runs each sandbox's process on this machine
internal/splittest     runs a package's tests in several processes of its test binary, for tests that change the environment
```
