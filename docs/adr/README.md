# Architecture decisions

Each record says what Tsune decided and why. Read the records before you change the structure
of Tsune. Records 0001 to 0038 use the old name of Tsune, as [0039](0039-the-product-is-tsune.md)
says.

## Change a decision

1. Write a new record that supersedes the old one. Name it `NNNN-short-title.md` with the next
   number.
2. Mark the old record superseded. Do not edit or delete the old record in any other way.

## Records

| Record | Decision |
| --- | --- |
| [0001](0001-modular-monolith.md) | Superseded by 0032. A modular monolith, hexagonal at the edges, with a dependency rule `internal/archtest` checks |
| [0002](0002-no-backward-compatibility.md) | No backward compatibility before the first users |
| [0003](0003-api-contract.md) | The public API is a protobuf contract in `api/`, served over Connect and generated into Go and TypeScript |
| [0004](0004-schema-migrations.md) | One goose migration history for SQLite and PostgreSQL, with a test that both schemas match |
| [0005](0005-typed-queries-with-sqlc.md) | Each module writes its queries once and sqlc generates them for SQLite and PostgreSQL behind one interface |
| [0006](0006-server-state-in-query-cache.md) | The web app holds server state in a TanStack Query cache, through Connect-Query |
| [0007](0007-job-event-log.md) | Every change to a job appends a versioned event to a gapless per-job log, apart from a run's activity stream |
| [0008](0008-live-updates-over-connect-streams.md) | The web app gets live updates over two Connect server streams, `WatchJob` with a `since_seq` cursor and `WatchJobs` |
| [0009](0009-projections-from-the-event-log.md) | Superseded by 0034. The `jobs` table and `human_touches` are projections of the job event log, rebuilt from a snapshot in each event |
| [0010](0010-transactional-outbox.md) | What Tsune sends outside itself is an outbox row written with its event, delivered by one worker with an idempotency key |
| [0011](0011-job-traces-from-the-outbox.md) | Each job is one OpenTelemetry trace, built from stored jobs, runs and steps and sent through the outbox |
| [0012](0012-retention-by-kind-of-data.md) | Retention keeps each kind of data for its own time: it compacts old step output to its end and keeps event facts |
| [0013](0013-durable-execution-with-dbos.md) | DBOS Transact runs orchestration behind the `Orchestrator` port, on SQLite and PostgreSQL, with one executor on the leader and a fixed application version |
| [0014](0014-pipelines-stay-a-straight-list.md) | Pipelines stay a straight list of steps: conditions live in a step's script, and fan-out is a linked job started by a trigger |
| [0015](0015-runner-protocol-over-one-stream.md) | A runner talks to the control plane over one Connect stream with JSON messages, and falls back to a long poll when the network cannot hold a stream |
| [0016](0016-control-plane-roles.md) | `tsune start --role` runs the API, the scheduler or the fan-out as processes of one binary, which share changes over PostgreSQL `LISTEN`/`NOTIFY` |
| [0017](0017-runner-sdk-and-conformance-suite.md) | A runner's side of the protocol is a public Go SDK in `api/runner/sdk`, and every runner passes one conformance suite in `api/runner/conformance` |
| [0018](0018-a-stateless-api-tier.md) | The API tier keeps no state of its own: the sign-in limit is in the database, and the e2e suite runs on three API replicas behind a load balancer |
| [0019](0019-the-merge-gate-runs-as-a-run-of-its-own.md) | The merge gate runs as a run of its own, in a fresh workspace at the pull request's head, and only that run hands a pull request over |
| [0020](0020-skills-one-router-and-formal-checks.md) | Nine principles behind one `core` router with implement and review modes, `jobs.Decide` checked in Go by bounded search and concurrent parts in TLA+, and the verify step opt-in until it moves into `default` |
| [0021](0021-one-label-tracker-for-forge-issues.md) | GitHub's and Forgejo's issues are one `labeltracker.Tracker` over a small `Host` port each forge fills, and GitHub's goes through `gh` |
| [0022](0022-credentials-stay-in-the-runners-proxy.md) | Model keys stay in an egress proxy, the runner's own or the cluster's, as does the forge token on local and Docker runners, and steps hold placeholders it fills in for the hosts each credential is bound to |
| [0023](0023-warm-workspaces-on-kubernetes-are-images.md) | Superseded by 0033. A Kubernetes runner keeps warm workspaces as images in the operator's registry, pushed by the runner and copied by an init container |
| [0024](0024-the-forge-decides-who-may-have-jidoka-write.md) | The forge decides who may have Tsune write: every job acts for someone, and one check asks the forge about them before Tsune starts, approves, pushes or merges |
| [0025](0025-a-review-is-told-what-earlier-reviews-found.md) | Each run reports its reviews, and later runs of the job, the merge gate run included, get them as claims to check. The merge still reads only the review that its own run wrote |
| [0026](0026-one-repository-per-job-and-a-home-repository.md) | A job keeps one repository: work across repositories is linked jobs, the operator names a project's home repository in `config.yaml`, other repositories are read-only, and a trigger can choose its linked jobs at run time |
| [0027](0027-the-forge-decides-who-may-read-a-repositorys-jobs.md) | The forge decides who may read a repository's jobs: each read asks which repositories the caller's account can read, by answers kept for an hour, and the store's queries take that set |
| [0028](0028-a-kubernetes-runner-registers-each-run-with-the-clusters-proxy.md) | A Kubernetes runner registers each run's password, tokens and keys with the cluster's egress proxy before its Job starts, so no step there holds a forge token |
| [0029](0029-metrics-are-scraped-from-a-listener-of-their-own.md) | Each control-plane process serves Prometheus metrics on a listener of its own behind an optional token, modules record through a `Meter` port, and only the leader reports the queue and the fleet |
| [0030](0030-the-public-site-is-static-files.md) | The public site is static files that Astro builds from `site/`, outside the binary, and its build fails on a broken link or a broken rule for a static site |
| [0031](0031-other-agents-read-as-their-owner-through-the-control-plane.md) | A coding agent outside Tsune reads a repository only while the owner of its token may read it on the forge, with a short GitHub token or through the control plane for Forgejo |
| [0032](0032-modules-around-one-job-core.md) | 15 modules around one job core that calls downward only, with features beside it, and a script that measures how far a change spreads |
| [0033](0033-kubernetes-runners-keep-no-warm-workspaces.md) | A Kubernetes runner keeps no warm workspaces and refuses the setting, so it registers only runs with the egress proxy |
| [0034](0034-the-jobs-row-is-the-truth.md) | The `jobs` row and `human_touches` are the truth, and the event log is their history: no event holds a copy of its job |
| [0035](0035-domain-driven-and-hexagonal.md) | Domain-driven design and hexagonal architecture are the core principles: each module of 0032 is a bounded context that owns its words, its rules and its tables, a job and its runs are one aggregate, `job/decide` is to have types of its own, and the packages of `platform` import nothing else from Tsune |
| [0036](0036-the-public-site-is-a-placeholder.md) | The public site is one page that holds the place of the new landing page, and the guides are on GitHub until they come back in the new look |
| [0037](0037-no-mcp-server.md) | Tsune has no MCP server, because it cost more to maintain and, for a developer tool, more to use: the run API replaces it now, and a CLI with `--json` and an agent skill are the plan and do not exist yet |
| [0038](0038-first-a-tool-for-one-person.md) | Tsune is first a tool for one person on one machine, with a terminal interface and commands as the main interfaces: it gives parts to build with, keeps the defaults in the program, runs steps in a sandbox by default, has no hosted service, and keeps more machines possible with five rules. The first version builds this, and most of it does not exist yet |
| [0039](0039-the-product-is-tsune.md) | The product is Tsune, and one change renames it everywhere with no alias: records 0001 to 0038 keep the old name, and the versions start again at `0.1.0` |
