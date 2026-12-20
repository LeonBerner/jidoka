# internal/metrics

The figures an operator scrapes from each control-plane process: the port modules record
through, and the adapter that serves them
([ADR 0029](../../docs/adr/0029-metrics-are-scraped-from-a-listener-of-their-own.md)).

## Owns

- `internal/metrics`: the port. `Meter` makes a `Counter`, a `Histogram` or a `Gauge`, each with
  labels, and a `GaugeFunc` or `CounterFunc` that a scrape reads; `Discard` records nothing;
  `Check` holds the rules every metric's name and labels follow, and `allowed` is every label a
  metric may carry. `Bound` caps the values of a label that a factory file or a runner's report
  names (`bound.go`).
- `internal/metrics/prometheus`: the adapter. `Registry` is a `Meter` that writes the Prometheus
  text format itself, and `Handler` serves it at `GET /metrics` behind an optional bearer token.
  `CollectRuntime` adds the Go runtime's and the process's figures (`runtime.go`).

## Invariants

- A module records through `Meter` and never imports the adapter or a metrics library. Only
  `internal/controlplane`, which opens `telemetry.metrics_listen`, picks the adapter
  ([`internal/archtest`](../archtest/imports_test.go)). OTLP push can be a second adapter.
- A label is one of `allowed`, whose values are few and fixed by Jidoka's code: never a job ID,
  run ID, branch, user, error text or text a model wrote. Every adapter calls `MustCheck`, so a
  metric with any other label panics when it is made
  (`TestAMetricTakesOnlyTheLabelsJidokaAllows`, `TestTheRegistryRefusesALabelJidokaDoesNotAllow`).
  Add a label to `allowed` only with a comment that says where its values come from.
- A label's values come from Jidoka's code, never from a request: a caller passes a constant, a
  name the API contract holds, or a kind the code lists. A pipeline's or step's name, a harness, a
  model or a repository goes through a `Bound`, which takes the first values it sees up to its
  limit and gives `Other` for the rest, and for any value that is long or holds a space
  (`TestValuesBeyondTheBoundBecomeOther`). Only a counter carries `repository`
  (`TestOnlyACounterCarriesTheRepository`). A counter or histogram takes one value
  for each of its labels, and any other number panics
  (`TestAValueForEachLabelOrAPanic`).
- `Registry.Names` lists every metric, the runtime's by each name it may write, so a check can
  hold the docs and the examples in `deploy/monitoring` to what Jidoka exports
  (`TestTheExampleDashboardAndAlertsNameOnlyMetricsJidokaExports` in `internal/controlplane`).
- A name starts with `jidoka_`, and a counter's, and only a counter's, ends in `_total`. A name is
  made once in a process. The one exception is the adapter's own `go_` and `process_` figures,
  which keep the names the Prometheus Go client gives them, so a dashboard for any Go program reads
  them (`TestTheRuntimeIsReportedUnderTheGoClientsNames`). The resident memory and open files come
  from `/proc`, so only Linux reports them.
- A `GaugeFunc` or `CounterFunc` reads memory, never a database: a scrape must not load anything.
- A gauge is set whole: `Set` replaces every value, and `Clear` stops reporting it, so a process
  that stops knowing a figure, such as a leader that lost its lease, reports nothing rather than
  a stale value.
- The adapter adds no dependency: the Prometheus Go client would add megabytes to the binary,
  as ADR 0011 found for the OpenTelemetry exporter. A scrape with a token set and a missing or
  wrong `Authorization: Bearer` gets 401, compared in constant time
  (`TestAScrapeWithoutTheTokenGets401`). The handler answers nothing but `/metrics`.

## Tests

- `go test ./internal/metrics` (unit)
- `go test ./internal/metrics/prometheus` (unit)
