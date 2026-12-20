# 0029: Metrics are scraped from a listener of their own, through a port Jidoka owns

*   **Status:** Accepted
*   **Date:** 2026-12-20
*   **Issue:** [#513](https://github.com/LeonBerner/jidoka/issues/513)

## Context

Jidoka sends each job as one trace, after the fact ([ADR 0011](0011-job-traces-from-the-outbox.md)),
and emits no metrics. Insights shows product figures, only in the web app. Nobody can tell from
outside whether work is flowing: how many runs wait and for how long, how full the runners are,
and how many runs are lost. [docs/slo.md](../slo.md) sets a claim latency objective that only the
load harness measures.

The control plane runs as several processes ([ADR 0016](0016-control-plane-roles.md)). Each keeps
its own counters, and only the leader may speak for the whole database.

## Decision

- **Metrics are scraped; traces stay pushed.** The control plane is a long-running server, so a
  scraper gets a liveness signal for free and an operator can check the endpoint with `curl`. It
  serves the Prometheus text format, which Prometheus and most other collectors and agents read.
  Traces are discrete events that the outbox retries, so ADR 0011 stands.
- **A listener of its own.** `telemetry.metrics_listen`, off when empty, serves `GET /metrics`
  and nothing else, in every role. The figures name activity, so they stay off the public port,
  and the main handler's hostname checks would refuse a scrape by pod IP. `/metrics` on the main
  listener never serves metrics.
- **Loopback is not a boundary.** Steps can share the network with the control plane, in the
  Docker image and on a local runner. The listener takes an optional bearer token,
  `JIDOKA_METRICS_TOKEN`, from the environment and never from `config.yaml`, and the control plane
  warns at start when the listener is on without one.
- **Every process is scraped directly**, not through a load balancer, because counters and
  histograms live in each process. A process records what it did itself: the process that commits
  a claim observes `jidoka_run_claim_seconds`, and the process that ends a lost run counts
  `jidoka_runs_lost_total`.
- **Only the leader reports figures about the whole database**, the queue and the fleet, and it
  clears them when it loses the lease. Otherwise every scheduler replica would report them again.
  It reads them on a timer, every 15 seconds, as one of the leader's background workers, and a
  scrape reads what the last look found, so no number of scrapes can load the database.
- **A small interface Jidoka owns.** Modules record through `metrics.Meter` and never import a
  metrics library or the adapter; `internal/archtest` holds the rule. Only the control plane picks
  the adapter. OTLP push can be a second adapter.
- **Bounded labels.** `metrics.Check` allows only the labels in one list, each with few values
  fixed by Jidoka's code. Never a job ID, run ID, branch, user, error text or text a model wrote.
  A value an operator or a runner names, a pipeline, a step, a harness, a model or a repository,
  goes through a `metrics.Bound`, which reports any past its first few as `other`, and only a
  counter carries a repository, since a histogram's buckets for each would be too many series.
- **The adapter writes the text format itself.** It needs counters, gauges set whole and
  histograms with fixed buckets, a few hundred lines. Measured on `linux/amd64`, stripped, the
  Prometheus Go client would add 412 KB (1.3%) to the binary, so size does not decide it; the four
  modules it brings (`client_golang`, `client_model`, `common`, `procfs`) do, for three kinds of
  metric. When Jidoka wants the Go runtime and process metrics the client collects, the adapter
  can switch to it without a module noticing.

### Alternatives

- **OTLP push to a collector.** It needs a collector reachable from every process, gives no
  liveness signal, and an operator cannot read it with `curl`. It stays possible as a second
  adapter of the same port.
- **Serve `/metrics` on the main listener.** It would publish activity on the public port and pass
  through the hostname checks, the session and the CSRF guard built for people.
- **Every scheduler reports the gauges.** Two replicas would double every sum, and a dashboard
  would need to know which one leads.

## Consequences

- An operator scrapes each process on its own address. On Kubernetes that is the pod's IP, and
  `deploy/kubernetes/control-plane-metrics` adds the port and a NetworkPolicy rule that admits
  only pods labelled as scrapers.
- `jidoka_run_claim_seconds` runs from `queued_at` to the committed claim, so it counts the wait
  for a free slot. The objective in docs/slo.md ends when the runner's executor receives the run,
  and the load harness always has a free slot, so the two differ in a real deployment.
- After a leader change the gauges move to the new leader within one look, and the old leader
  reports none.

## Update, 2026-12-20: the control plane and the services it calls

[#514](https://github.com/LeonBerner/jidoka/issues/514) measures the API, the streams, the outbox,
the lease, the database pool and every forge, tracker and collector call. It keeps the decisions
above and adds these:

- **The adapter still writes the format itself**, the Go runtime's and the process's figures
  included. They are a handful of values from `runtime/metrics`, `getrusage` and `/proc`, under
  the names the Prometheus Go client gives them, so the four modules still buy nothing. They are
  the adapter's, not a module's, so they are the one exception to the `jidoka_` prefix.
- **Services are measured at their ports.** The control plane wraps each `forge.Forge`,
  `tracker.Tracker` and span exporter where it builds them, so a new adapter is measured under the
  same names, and a wrapper that embeds nothing stops compiling when a port grows a method. A
  forge is named by its kind and never by its host, which config.yaml sets.
- **No remaining rate limit.** `gh` prints no response headers unless each call asks for them, a
  GitHub App has one budget for each installation, and Forgejo sends none. Calls that a service
  refused for its limit are counted as `rate_limited` instead.
- **Event delivery is measured where one clock holds both ends**: from a process taking a batch of
  events to its commit. The objective's other hops cross machines, so only the load harness
  measures it.
