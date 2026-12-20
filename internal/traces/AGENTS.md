# internal/traces

A job as one OpenTelemetry trace, built from facts Jidoka stored.

## Owns

- `internal/traces`: the span model (`Span`, `Attr`, `TraceID`, `SpanID`), the derivation of
  span IDs, `TraceParent`, and the pure builders `JobSpan` and `RunSpans`. It does no I/O.
- `internal/traces/otlp`: `Exporter`, which posts spans to an OTLP/HTTP collector as protobuf
  `TracesData`, with the headers in `OTEL_EXPORTER_OTLP_HEADERS`. It imports only the OTLP
  message packages, never the collector's gRPC service.

## Invariants

- It knows no module: it imports only `api/...` and its own packages
  ([`internal/archtest`](../archtest/imports_test.go)). The engine reads the stores and hands it
  plain facts (`JobFacts`, `RunFacts` with the runner's `StageResult`s).
- A span ID is derived, never random. It is the first 8 bytes of SHA-256 over the trace ID and
  the span's path. The path is `job`, `run/<run id>`, `run/<run id>/step/<position>`, then
  `/agent/<n>` and `/tool/<n>` ([ADR 0011](../../docs/adr/0011-job-traces-from-the-outbox.md)).
  The engine names a step's span with `StepSpan` before the step runs, so a builder and the engine
  never compute a path twice (`TestARunIsParentedToItsJobAndItsStepsToTheRun`).
- Only names, IDs, states, times, models and counts become attributes. A builder names each
  attribute that it sets, so the exporter sends no new field of a fact until someone adds it. A
  prompt, a report, agent output, a tool's input or output, a gate's message, an error's text, a
  pipeline input and a secret are never attributes. A failed span's status says only its state
  (`TestNoSpanCarriesWhatARunSaysOrDoes`). Before you add an attribute, check that its value
  cannot hold text that a person or a model wrote.
- The runner's evidence is untrusted, so the builders bound it. A run's trace takes at most
  `maxStages` steps, and a step at most `maxAgentsPerStage` agents and `runnerv1.MaxToolCalls`
  tool calls (`TestAtMostMaxStagesAndMaxAgentsGetSpans`). A tool's name is text that a model
  wrote. A span keeps the name only when it matches `^[A-Za-z0-9_.:/-]{1,128}$`. Otherwise the
  attribute and the span's name say `other` (`TestAToolNameThatIsNotANameIsReportedAsOther`).
  When a run has both its start and its end, the builders clamp the times of every child span
  into them. So no span is outside its run or wraps when it is encoded
  (`TestSpansStayInsideTheRun`).
- A step that was skipped or has no start time has no span. An agent or a tool with no time
  takes its parent's time, so a runner that reports less still gives a valid trace.
- The exporter times out after 10 s and follows no redirect, because it would forward the API key
  headers (`TestARedirectIsNotFollowed`). It wraps `traces.ErrPermanent` for spans that it cannot
  encode, and for a 4xx answer other than 408 and 429
  (`TestACollectorsRefusalIsPermanentOnlyWhenAnotherTryCannotHelp`). The engine's outbox drops an
  error that wraps `traces.ErrPermanent` instead of retrying it. The exporter names a bad
  `OTEL_EXPORTER_OTLP_HEADERS` pair by its position, never by its text, because the text can be a
  token. The exporter uses an endpoint whose path ends in `/v1/traces` as written.
- The exporter makes one request for each `Export` and does not retry. The outbox retries with its
  backoff ([ADR 0010](../../docs/adr/0010-transactional-outbox.md)).

## Tests

- `go test ./internal/traces` (unit)
- `go test ./internal/traces/otlp` (contract: a fake collector over HTTP)
