# 0011: Each job is one OpenTelemetry trace, built from what Jidoka stored and sent through the outbox

*   **Status:** Accepted
*   **Date:** 2026-12-07
*   **Epic:** [#67](https://github.com/LeonBerner/jidoka/issues/67), issue [#83](https://github.com/LeonBerner/jidoka/issues/83)

## Context

Jidoka stores tokens and cost in its own tables. Nobody can see a job as one trace in a standard
tool such as Jaeger, Tempo or Honeycomb.

A job can last for days, from intake through gates and reviews to a merge, and the control plane
restarts in between. A run's steps, agents and tool calls happen on a runner, often in a sandbox
that cannot reach a collector.

## Decision

A job is one trace. Jidoka builds its spans after the fact, from the job, its runs and its steps
as Jidoka stored them. It sends them to an OTLP/HTTP collector through the outbox
([ADR 0010](0010-transactional-outbox.md)). No span stays open in memory, and no runner
talks to a collector.

### The trace

```text
job                                   created → done, failed or cancelled
└── run                               one per run, from claim to end
    └── step <name>                   one per step that ran
        └── invoke_agent <agent>      one per agent the step ran
            └── execute_tool <tool>   one per tool call, up to 512 per agent
```

- **Trace ID.** 16 random bytes. Jidoka stores them on the job as `trace_id` when it creates the
  job. A job created while tracing is off has no trace ID, and Jidoka never traces it.
- **Span IDs.** Jidoka derives them, and they are not random. A span ID is the first 8 bytes of
  SHA-256 over the trace ID and the span's path. The path is `job`, `run/<run id>`,
  `run/<run id>/step/<position>`, `…/agent/<n>` or `…/tool/<n>`. The control plane can name a step's span
  before the step runs, and a retried export sends the same IDs.
- **When spans are sent.** `jobs.Decide` returns a `Trace` effect, which becomes a `trace`
  outbox row. There is one row when a run ends (the run's whole subtree). There is one more when
  the job moves to `done`, `failed` or `cancelled` (the job span, ending at that move). A job
  that runs again after it ended sends its job span again with the same ID and a later end.
- **Attributes.** Only names, IDs, states, times, models and counts. The `gen_ai.*` attributes
  follow the OpenTelemetry GenAI semantic conventions: `gen_ai.operation.name`
  (`invoke_agent`, `execute_tool`), `gen_ai.agent.name`, `gen_ai.provider.name`,
  `gen_ai.request.model`, `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens` and
  `gen_ai.tool.name`. Jidoka's own are under `jidoka.*`.
- **No content in attributes.** Some values are never attributes: a prompt, a report, agent
  output, a tool's input or output, and a gate's message or details. An error's text, a
  pipeline var and a secret are never attributes either. A failed span says only its state.
- **Trace context to runners.** Each step in a traced run carries its span's W3C
  `traceparent` (`runnerv1.Step.TraceParent`). The runner sets it as `TRACEPARENT` in the
  step's environment, so a tool that traces itself joins the job's trace.
- **Evidence from the runner.** `jidoka agent` records each agent's start, end, input and output
  tokens and tool calls (names and times only) in `usage.json`. The runner returns them in
  `runnerv1.StageResult.Agents`, with each step's `StartedAt`.
- **Configuration.** Tracing is off by default. `telemetry.otlp_endpoint` in `config.yaml` turns it
  on. Headers such as an API key come from the standard `OTEL_EXPORTER_OTLP_HEADERS` variable, never
  from `config.yaml`.

### Alternatives

- **Live spans from the OpenTelemetry SDK.** A span must start and end in one process. A job
  span would be lost at every restart, and runners would each need a collector they can reach.
- **Runners export their own spans.** This needs a collector that every sandbox can reach, and
  a second place to configure it. A lost runner loses its spans.
- **Export from the event log alone.** Job events say nothing about steps, agents or tools,
  which live in the runs store.

## Consequences

- A collector that is down delays spans and loses none. Rows retry with the outbox's backoff.
- OTLP has no idempotency key. A crash between the send and the mark on a row sends its spans
  again, with the same IDs.
- The exporter posts the OTLP `TracesData` message with `net/http`. Only
  `go.opentelemetry.io/proto/otlp`'s message packages join the binary. The OpenTelemetry
  exporter would also link the collector's gRPC service and add about 8 MB, a 23% larger binary.
  Runners gain nothing.
