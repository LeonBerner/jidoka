# internal/traces

The traces module turns a job into one OpenTelemetry trace, built from facts that Jidoka stored.

## Owns

- `internal/traces`: the span model (`Span`, `Attr`, `TraceID`, `SpanID`), the derivation of
  span IDs, `TraceParent`, and the pure builders `JobSpan` and `RunSpans`. It does no I/O.
- `internal/traces/otlp`: `Exporter`, which posts spans to an OTLP/HTTP collector as protobuf
  `TracesData`, with the headers in `OTEL_EXPORTER_OTLP_HEADERS`. It imports only the OTLP
  message packages, never the collector's gRPC service.

## Invariants

### Building spans

- **It knows no module.** The module imports only `api/...` and its own packages. The engine
  reads the stores and hands it plain facts (`JobFacts`, `RunFacts` with the runner's
  `StageResult`s). Held by [`internal/archtest`](../archtest/imports_test.go).
- **Derived span IDs.** A span ID is derived, never random. It is the first 8 bytes of SHA-256 over
  the trace ID and the span's path. This means that a repeated export gives the same IDs ([ADR
  0011](../../docs/adr/0011-job-traces-from-the-outbox.md)).
- **Span paths.** The path is `job`, `run/<run id>`, `run/<run id>/step/<position>`, then
  `/agent/<n>` and `/tool/<n>`. The engine names a step's span with `StepSpan` before the step
  runs, so a builder and the engine never compute a path twice. Held by
  `TestARunIsParentedToItsJobAndItsStepsToTheRun`.
- **Missing times.** A step that was skipped or has no start time has no span. An agent or a tool
  with no time takes its parent's time, so a runner that reports less still gives a valid trace.

### What a span carries

- **Facts only.** Only names, IDs, states, times, models and counts become attributes. A builder
  names each attribute that it sets, so the exporter sends no new field of a fact until someone adds
  it.
- **Never text.** No attribute holds a prompt, a report or agent output. None holds a tool's
  input or output, a gate's message or an error's text. None holds a pipeline input or a secret.
  A failed span's status says only its state. Held by `TestNoSpanCarriesWhatARunSaysOrDoes`.
- **Before you add an attribute.** Check that its value cannot hold text that a person or a model
  wrote.

### Untrusted evidence

- **Bounds.** The runner's evidence is untrusted, so the builders bound it. A run's trace takes at
  most `maxStages` steps. A step takes at most `maxAgentsPerStage` agents and
  `runnerv1.MaxToolCalls` tool calls. Held by `TestAtMostMaxStagesAndMaxAgentsGetSpans`.
- **Tool names.** A tool's name is text that a model wrote. A span keeps the name only when it
  matches `^[A-Za-z0-9_.:/-]{1,128}$`. Otherwise the attribute and the span's name say `other`.
  Held by `TestAToolNameThatIsNotANameIsReportedAsOther`.
- **Times stay inside the run.** When a run has both its start and its end, the builders clamp the
  times of every child span into them. This means that no span is outside its run or wraps when it
  is encoded. Held by `TestSpansStayInsideTheRun`.

### The exporter

- **Timeouts and redirects.** The exporter times out after 10 s. It follows no redirect, because
  a redirect would forward the API key headers. Held by `TestARedirectIsNotFollowed`.
- **Permanent errors.** The exporter wraps `traces.ErrPermanent` for spans that it cannot encode.
  It also wraps it for a 4xx answer other than 408 and 429. The engine's outbox drops an error
  that wraps `traces.ErrPermanent` and does not retry it. Held by
  `TestACollectorsRefusalIsPermanentOnlyWhenAnotherTryCannotHelp`.
- **Bad headers.** The exporter names a bad `OTEL_EXPORTER_OTLP_HEADERS` pair by its position,
  never by its text, because the text can be a token.
- **The endpoint.** The exporter uses an endpoint whose path ends in `/v1/traces` as written.
- **No retries.** The exporter makes one request for each `Export` and does not retry. The outbox
  retries with its backoff ([ADR 0010](../../docs/adr/0010-transactional-outbox.md)).

## Tests

- `go test ./internal/traces` (unit)
- `go test ./internal/traces/otlp` (contract: a fake collector over HTTP)
