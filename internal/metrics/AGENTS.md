# internal/metrics

The figures an operator scrapes from each control-plane process: the port modules record
through, and the adapter that serves them
([ADR 0029](../../docs/adr/0029-metrics-are-scraped-from-a-listener-of-their-own.md)).

## Owns

- `internal/metrics`: the port. `Meter` makes a `Counter`, a `Histogram` or a `Gauge`;
  `Discard` records nothing; `Check` holds the rules every metric's name and labels follow, and
  `allowed` is every label a metric may carry.
- `internal/metrics/prometheus`: the adapter. `Registry` is a `Meter` that writes the Prometheus
  text format itself, and `Handler` serves it at `GET /metrics` behind an optional bearer token.

## Invariants

- A module records through `Meter` and never imports the adapter or a metrics library. Only
  `internal/controlplane`, which opens `telemetry.metrics_listen`, picks the adapter
  ([`internal/archtest`](../archtest/imports_test.go)). OTLP push can be a second adapter.
- A label is one of `allowed`, whose values are few and fixed by Jidoka's code: never a job ID,
  run ID, branch, user, error text or text a model wrote. Every adapter calls `MustCheck`, so a
  metric with any other label panics when it is made
  (`TestAMetricTakesOnlyTheLabelsJidokaAllows`, `TestTheRegistryRefusesALabelJidokaDoesNotAllow`).
  Add a label to `allowed` only with a comment that says where its values come from.
- A name starts with `jidoka_`, and a counter's, and only a counter's, ends in `_total`. A name is
  made once in a process.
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
