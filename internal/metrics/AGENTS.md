# internal/metrics

The metrics module holds the figures that an operator scrapes from each control-plane process. It
has the port that modules record through, and the adapter that serves the figures
([ADR 0029](../../docs/adr/0029-metrics-are-scraped-from-a-listener-of-their-own.md)).

## Owns

- `internal/metrics`: the port.
  - `Meter` makes a `Counter`, a `Histogram` or a `Gauge`, each with labels. It also makes a
    `GaugeFunc` or a `CounterFunc` that a scrape reads.
  - `Discard` records nothing.
  - `Check` holds the rules that every metric's name and labels follow. `allowed` is every label
    that a metric can carry.
  - `Bound` (`bound.go`) caps the values of a label that a factory file or a runner's report
    names.
- `internal/metrics/prometheus`: the adapter.
  - `Registry` is a `Meter` that writes the Prometheus text format itself.
  - `Handler` serves it at `GET /metrics` behind an optional bearer token.
  - `CollectRuntime` (`runtime.go`) adds the Go runtime's and the process's figures.

## Invariants

### The port

- **Modules use the port.** A module records through `Meter` and never imports the adapter or a
  metrics library. Only `internal/controlplane`, which opens `telemetry.metrics_listen`, picks the
  adapter. This means that OTLP push can be a second adapter. Held by
  [`internal/archtest`](../archtest/imports_test.go).
- **No database in a scrape.** A `GaugeFunc` or a `CounterFunc` reads memory, never a database,
  because a scrape must not load anything.
- **Gauges are set whole.** A caller sets a gauge whole. `Set` replaces every value, and `Clear`
  stops reporting the gauge. This means that a process that stops knowing a figure reports nothing,
  not a stale value. An example is a leader that lost its lease.

### Labels

- **Allowed labels only.** A label is one of `allowed`. Its values are few, and Jidoka's code
  fixes them. A label value is never a job ID, run ID, branch, user, error text or text that a
  model wrote. Each of those would make a new series.
- **A wrong label panics.** Every adapter calls `MustCheck`, so a metric with any other label
  panics when Jidoka makes it. Add a label to `allowed` only with a comment that says where its
  values come from. Held by `TestAMetricTakesOnlyTheLabelsJidokaAllows` and
  `TestTheRegistryRefusesALabelJidokaDoesNotAllow`.
- **Values come from code.** A label's values come from Jidoka's code, never from a request. A
  caller passes a constant, a name that the API contract holds, or a kind that the code lists.
- **Bounds.** A pipeline's or step's name, a harness, a model or a repository goes through a
  `Bound`. A `Bound` takes the first values that it sees, up to its limit, and gives `Other` for
  the rest. It also gives `Other` for any value that is long or holds a space. Held by
  `TestValuesBeyondTheBoundBecomeOther`.
- **Repository on counters only.** Only a counter carries `repository`. Held by
  `TestOnlyACounterCarriesTheRepository`.
- **One value per label.** A counter or a histogram takes one value for each of its labels, and
  any other number panics. Held by `TestAValueForEachLabelOrAPanic`.

### Names

- **The rules.** A name starts with `jidoka_`. A counter's name, and only a counter's, ends in
  `_total`. A process makes each name once.
- **The runtime exception.** The adapter's own `go_` and `process_` figures are the one
  exception. They keep the names that the Prometheus Go client gives them, so a dashboard for any
  Go program reads them. The resident memory and open files come from `/proc`, so only Linux
  reports them. Held by `TestTheRuntimeIsReportedUnderTheGoClientsNames`.
- **Every name is listed.** `Registry.Names` lists every metric, and lists the runtime's metrics by
  each name that it can write. This lets a check hold the docs and the examples in
  `deploy/monitoring` to what Jidoka exports. Held by
  `TestTheExampleDashboardAndAlertsNameOnlyMetricsJidokaExports` in `internal/controlplane`.

### The adapter

- **No dependency.** The adapter adds no dependency. The Prometheus Go client would add megabytes
  to the binary, as ADR 0011 found for the OpenTelemetry exporter.
- **The token.** When a token is set, a scrape with a missing or wrong `Authorization: Bearer`
  gets 401. The handler compares the token in constant time, so its timing tells nothing. Held by
  `TestAScrapeWithoutTheTokenGets401`.
- **One path.** The handler answers nothing but `/metrics`.

## Tests

- `go test ./internal/metrics` (unit)
- `go test ./internal/metrics/prometheus` (unit)
