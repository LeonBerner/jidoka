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
- A span ID is derived, never random: the first 8 bytes of SHA-256 over the trace ID and the
  span's path, `job`, `run/<run id>`, `run/<run id>/step/<position>`, then `/agent/<n>` and
  `/tool/<n>` ([ADR 0011](../../docs/adr/0011-job-traces-from-the-outbox.md)). The engine names a
  step's span before the step runs with `StepSpan`, so a builder and the engine never compute a
  path twice (`TestARunIsParentedToItsJobAndItsStepsToTheRun`).
- Only names, IDs, states, times, models and counts become attributes. A builder names each
  attribute it sets, so a new field of a fact is not exported until someone adds it. A prompt, a
  report, agent output, a tool's input or output, a gate's message, an error's text, a pipeline
  input and a secret are never attributes, and a failed span's status says only its state
  (`TestNoSpanCarriesWhatARunSaysOrDoes`). Add an attribute only after checking its value cannot
  hold text a person or a model wrote.
- The runner's evidence is untrusted, so it is bounded. A run's trace takes at most `maxStages`
  steps, and a step at most `maxAgentsPerStage` agents and `runnerv1.MaxToolCalls` tool calls
  (`TestAtMostMaxStagesAndMaxAgentsGetSpans`). A tool's name is model-written text: a span keeps
  it only when it matches `^[A-Za-z0-9_.:/-]{1,128}$` and says `other` otherwise, in the
  attribute and in the span's name (`TestAToolNameThatIsNotANameIsReportedAsOther`). When a run
  has both its start and end, every child span's times are clamped into them, so none is outside
  its run or wraps when encoded (`TestSpansStayInsideTheRun`).
- A step that was skipped or has no start time has no span, and an agent or tool with no time
  takes its parent's, so a runner that reports less still gives a valid trace.
- The exporter times out after 10 s and follows no redirect, because it would forward the API key
  headers (`TestARedirectIsNotFollowed`). It wraps `traces.ErrPermanent`, which the engine's outbox
  drops instead of retrying, for spans that cannot be encoded and for a 4xx answer other than 408
  and 429 (`TestACollectorsRefusalIsPermanentOnlyWhenAnotherTryCannotHelp`). A bad
  `OTEL_EXPORTER_OTLP_HEADERS` pair is named by its position, never its text, which can be a
  token. An endpoint whose path ends in `/v1/traces` is used as written.
- The exporter makes one request for each `Export` and does not retry. The outbox retries with its
  backoff ([ADR 0010](../../docs/adr/0010-transactional-outbox.md)).

## Tests

- `go test ./internal/traces` (unit)
- `go test ./internal/traces/otlp` (contract: a fake collector over HTTP)
