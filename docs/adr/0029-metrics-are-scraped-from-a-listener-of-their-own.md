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
