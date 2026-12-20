# 0029: Metrics are scraped from a listener of their own, through a port Jidoka owns

*   **Status:** Accepted
*   **Date:** 2026-12-20
*   **Issue:** [#513](https://github.com/LeonBerner/jidoka/issues/513)

## Context

Jidoka sends each job as one trace, after the fact
([ADR 0011](0011-job-traces-from-the-outbox.md)), and emits no metrics. Insights shows product
figures, only in the web app. Nobody can tell from outside whether work flows. Nobody outside sees these figures:

- how many runs wait, and for how long
- how full the runners are
- how many runs are lost.

[docs/slo.md](../slo.md) sets an objective for claim latency that only the load harness measures.

The control plane runs as several processes ([ADR 0016](0016-control-plane-roles.md)). Each keeps
its own counters, and only the leader can speak for the whole database.

## Decision

- **Scrapers pull metrics, and Jidoka still pushes traces.** The control plane is a long-running
  server, so a scraper gets a liveness signal for free, and an operator can check the endpoint with
  `curl`. The control plane serves the Prometheus text format, which Prometheus and most other
  collectors and agents read. Traces are discrete events that the outbox retries, so ADR 0011
  stands.
- **A listener of its own.** `telemetry.metrics_listen`, off when empty, serves `GET /metrics`
  and nothing else, in every role. The figures name activity, so they stay off the public port.
  Also, the hostname checks of the main handler would refuse a scrape by pod IP. `/metrics` on
  the main listener never serves metrics.
- **Loopback is not a boundary.** Steps can share the network with the control plane, in the
  Docker image and on a local runner. The listener takes an optional bearer token,
  `JIDOKA_METRICS_TOKEN`, from the environment and never from `config.yaml`. The control plane
  warns at start when the listener is on without one.
- **A scraper reads every process directly**, not through a load balancer, because counters and
  histograms live in each process. A process records what it did itself. The process that
  commits a claim observes `jidoka_run_claim_seconds`. The process that ends a lost run counts
  `jidoka_runs_lost_total`.
- **Only the leader reports figures about the whole database**, the queue and the fleet. It
  clears them when it loses the lease. Otherwise every scheduler replica would report them again.
  The leader reads them on a timer, every 15 seconds, as one of its background workers. A scrape
  reads what the last look found, so no number of scrapes can load the database.
- **A small interface Jidoka owns.** Modules record through `metrics.Meter`, and never import a
  metrics library or the adapter. `internal/archtest` holds the rule. Only the control plane
  picks the adapter. OTLP push can be a second adapter.
- **Bounded labels.** `metrics.Check` allows only the labels in one list. Each label has few
  values, and Jidoka's code fixes them. A label is never a job ID, run ID, branch, user, error
  text or text that a model wrote.
- **Values from outside go through a bound.** Some values come from an operator or a runner: a
  pipeline, a step, a harness, a model or a repository. Such a value goes through a
  `metrics.Bound`, which reports any value past its first few as `other`. Only a counter carries
  a repository, because the buckets of a histogram for each repository would be too many series.
- **The adapter writes the text format itself.** It needs counters, gauges set whole and
  histograms with fixed buckets, a few hundred lines. We measured the Prometheus Go client on
  `linux/amd64`, stripped. It would add 412 KB (1.3%) to the binary, so size does not decide it.
  The four modules that it brings decide it (`client_golang`, `client_model`, `common`,
  `procfs`), for three kinds of metric. When Jidoka wants the Go runtime and process metrics
  that the client collects, the adapter can switch to it without a module noticing.

### Alternatives

- **OTLP push to a collector.** It needs a collector that every process can reach, and it gives
  no liveness signal. An operator cannot read it with `curl`. It stays possible as a second
  adapter of the same port.
- **Serve `/metrics` on the main listener.** It would publish activity on the public port. It
  would also pass through the hostname checks, the session and the CSRF guard that Jidoka built
  for people.
- **Every scheduler reports the gauges.** Two replicas would double every sum, and a dashboard
  would need to know which one leads.

## Consequences

- An operator scrapes each process on its own address. On Kubernetes that is the pod's IP.
  `deploy/kubernetes/control-plane-metrics` adds the port, and a NetworkPolicy rule that admits
  only pods labelled as scrapers.
- `jidoka_run_claim_seconds` runs from `queued_at` to the committed claim, so it counts the wait
  for a free slot. The objective in docs/slo.md ends when the runner's executor receives the run.
  The load harness always has a free slot, so the two differ in a real deployment.
- After a leader change, the gauges move to the new leader within one look, and the old leader
  reports none.

## Update, 2026-12-20: the control plane and the services it calls

[#514](https://github.com/LeonBerner/jidoka/issues/514) measures the API, the streams, the outbox,
the lease, the database pool and every forge, tracker and collector call. It keeps the decisions
above and adds these:

- **The adapter still writes the format itself**, the Go runtime's and the process's figures
  included. They are a handful of values from `runtime/metrics`, `getrusage` and `/proc`. They
  use the names that the Prometheus Go client gives them, so the four modules still buy nothing.
  They belong to the adapter, not to a module, so they are the one exception to the `jidoka_`
  prefix.
- **Jidoka measures services at their ports.** The control plane wraps each `forge.Forge`,
  `tracker.Tracker` and span exporter where it builds them, so the wrappers measure a new
  adapter under the same names. A wrapper that embeds nothing stops compiling when a port grows a
  method. A forge carries the name of its kind, and never of its host, which config.yaml sets.
- **No remaining rate limit.** `gh` prints no response headers unless each call asks for them. A
  GitHub App has one budget for each installation, and Forgejo sends none. Instead, the wrappers
  count the calls that a service refused for its limit as `rate_limited`.
- **Jidoka measures event delivery where one clock holds both ends**: from the moment a process
  takes a batch of events to its commit. The other hops of the objective cross machines, so only the
  load harness measures the objective.
