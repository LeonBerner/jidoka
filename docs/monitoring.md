# Monitoring

Jidoka tells you what its jobs and its control plane do in two ways. Each job can be one
OpenTelemetry trace in your trace collector. Each control plane process can serve metrics in the
Prometheus text format. Jidoka also keeps an event log for each job, which you can export for an
audit and use to rebuild the job tables.

## Turn on job traces

1. Set `telemetry.otlp_endpoint` in `config.yaml` to the base URL of an OTLP/HTTP collector.
   The collector can be Jaeger, Tempo, Honeycomb or an OpenTelemetry Collector.
2. If the collector needs credentials, such as a Honeycomb API key, put them in the standard
   `OTEL_EXPORTER_OTLP_HEADERS` variable (`x-honeycomb-team=...`). Set it for the control plane
   process.
   Never put them in `config.yaml`.
3. Restart the control plane.
   Every job created from then on is one trace. **Settings → Integrations** in the web app says
   whether traces are on.

## Scrape the metrics

1. Set `telemetry.metrics_listen` in `config.yaml` to an address of its own, such as
   `127.0.0.1:9464`.
   It must differ from `server.listen`.
2. Set `JIDOKA_METRICS_TOKEN` in the control plane's environment, such as from
   `openssl rand -hex 32`.
   Without it, anything that reaches the address can read the metrics, and the control plane
   warns at start.
3. Restart the control plane.
4. Check that a scrape works:

   ```sh
   curl -H "Authorization: Bearer $JIDOKA_METRICS_TOKEN" http://127.0.0.1:9464/metrics
   ```

5. Add each control plane process to your scraper on its own address, not through a load
   balancer. Each process keeps its own counters and histograms:

   ```yaml
   scrape_configs:
     - job_name: jidoka
       authorization:
         credentials_file: /etc/prometheus/jidoka-metrics-token
       static_configs:
         - targets: ["127.0.0.1:9464"]
   ```

Prometheus, the OpenTelemetry Collector's Prometheus receiver, Grafana Alloy and most other agents
read the format.

### Scrape the metrics on Kubernetes

1. Add the `deploy/kubernetes/control-plane-metrics` component.
   It opens the port, and admits pods labelled `jidoka.dev/metrics-scraper: "true"` in a namespace
   labelled the same.
2. Set `metrics_listen: 0.0.0.0:9464` in `config.yaml`.
3. Create the `jidoka-metrics` Secret with a `JIDOKA_METRICS_TOKEN` key.

### Use the example dashboard and alerts

[`deploy/monitoring`](../deploy/monitoring) has examples to adapt. Nothing in Jidoka depends on
Grafana or Prometheus. A test fails when either example names a metric that Jidoka does not export.

- `grafana-dashboard.json`: a Grafana dashboard with the queue and the runners, the work, the
  control plane, and the services that it calls.
- `alerts.yaml`: Prometheus alert rules. They fire for a process that is down, no leader, an
  oldest queued run that is too old, and lost runs. They also fire for an outbox that does not
  drain, and claim latency over its objective.

## Rebuild the job tables

The jobs table, and the human touches that the Jobs list, the job page and the stats read, come
from each job's event log.

1. Run:

   ```sh
   jidoka admin rebuild-projections
   ```

   It writes each job whose row or touches differ from its log to match the log. It prints how
   many jobs it checked, changed and skipped.

The command is safe to run while the server runs. A second run changes nothing.

## Export and import a job's events

An export holds each job in the format of the database that it came from. Import it with the same
version of Jidoka.

1. Export the event logs of one or more jobs, and import them into another database:

   ```sh
   jidoka admin export-events <job-id>... > events.jsonl
   jidoka admin import-events events.jsonl   # or - for standard input, which is the default
   ```

   `import-events` prints how many jobs were new, and how many already had the same log.

## Spans

```text
job                                   created → done, failed or cancelled
└── run                               one per run
    └── step <name>                   one per step that ran
        └── invoke_agent <agent>      one per agent the step ran
            └── execute_tool <tool>   one per tool call, up to 512 per agent
```

Spans carry names, IDs, states, times, models, and token and tool-call counts:

- `gen_ai.*` attributes, as the OpenTelemetry GenAI conventions define them.
- `jidoka.*` attributes for the repository, pipeline, step and states.

A tool whose name is not made of letters, digits and `_ . : / -` (at most 128) shows as `other`. A
span never carries a prompt, a report, agent output, or a tool's input or output. It never carries a
gate's message or details, an error's text, a pipeline input or a secret. A failed span says only
its state.

## Event export format

`export-events` writes each job's whole log, oldest event first, with one JSON object a line:

| Field | What it holds |
| --- | --- |
| `job_id` | The job |
| `seq` | The event's number in the job's log, from 1 |
| `type` | The kind of event |
| `version` | The version of the event's format |
| `actor` | Who or what caused the event |
| `at` | The event's time, as the store stamped it |
| `body` | What the event records |
| `job` | The job as that event left it. It is absent when the event has no snapshot |

## Metrics

Each table lists a metric's type, its labels and what it means.

### The queue and the runners

The leader reports the gauges. The process that does the work records the rest.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_runs_queued` | gauge | | Runs waiting for a runner. The leader reports it |
| `jidoka_runs_running` | gauge | | Runs a runner holds. The leader reports it |
| `jidoka_oldest_queued_run_age_seconds` | gauge | | How long the oldest queued run waited, `0` when none waits. The leader reports it |
| `jidoka_runners_online` | gauge | `isolation`: `none`, `process`, `container`, `gvisor`, `microvm` | Runners that made contact in the last 90 seconds. The leader reports it |
| `jidoka_runner_slots` | gauge | | Runs the online runners can hold at once. The leader reports it |
| `jidoka_runner_slots_used` | gauge | | Runs the online runners hold. The leader reports it |
| `jidoka_run_claim_seconds` | histogram | | Seconds from a run's `queued_at` to a runner's claim of it, recorded by the process that commits the claim |
| `jidoka_runs_lost_total` | counter | | Runs ended as lost because their runner stopped renewing the lease, counted by the process that ends them |

### The work

The process that commits a fact records it, once its transaction commits.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_runs_ended_total` | counter | `pipeline`, `repository`, `outcome` (`succeeded`, `failed`, `timed_out`, `waiting` at a gate, `cancelled`, `interrupted` when the runner was lost) | Runs a runner held that ended. A queued run that never started is not counted |
| `jidoka_run_duration_seconds` | histogram | `pipeline`, `outcome` | Seconds from a runner's claim of a run to the commit of its end |
| `jidoka_step_duration_seconds` | histogram | `pipeline`, `step`, `outcome` (`succeeded`, `failed`, `timed_out`, `cancelled`, `waiting`, or `other`) | Seconds a step that ran took, as its runner reported when the run ended. A step that never ran is left out. `_count` with `outcome="failed"` counts failed steps |
| `jidoka_run_retries_total` | counter | `pipeline`, `reason` (`runner_lost`, `run_failed`, `usage_limit`) | Times a job ran again, or waited to, by its pipeline's retry policy after a run ended |
| `jidoka_steward_runs_total` | counter | `pipeline`, `reason` (`failed_check`, `conflict`, `review` when a review bot asked for changes) | Times PR Steward sent a job to work on its pull request again |
| `jidoka_gate_wait_seconds` | histogram | `pipeline`, `outcome` (`approved`, `denied`, `timed_out`, `cancelled`, `other`) | Seconds a job waited at a gate, observed when the wait ends |
| `jidoka_tokens_total` | counter | `harness`, `model` (`default` when the agent left it to its harness), `kind` (`input` with cached input included, `output`) | Tokens the agents of the runs that ended used, as their runners reported |

### The API and the streams

Each process reports its own.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_api_request_seconds` | histogram | `method` (a procedure, such as `jidoka.v1.JobService/ListJobs`), `code` (its Connect code, such as `ok`, `not_found` or `unauthenticated`) | Seconds this process took to answer a unary call of the API or the runner protocol, a refused one included. `unknown` is a call Connect refused before its handler ran, such as one whose body does not parse. `jidoka.runner.v1.RunnerProtocol/Exchange` waits up to 25 seconds for a run, so leave it out of a latency alert |
| `jidoka_streams_open` | gauge | `kind`: `watch` (`WatchJobs`, `WatchJob`), `runner` | Streams this process holds open. A stream is counted, never timed |
| `jidoka_run_event_batch_seconds` | histogram | `outcome`: `stored`, `refused` | Seconds from this process taking a batch of a run's events from its runner's stream to having stored it |
| `jidoka_leader` | gauge | | `1` while this process holds the `control-plane` lease and runs the leader's work, `0` otherwise |

### The outbox

The leader reports the gauges. The process that sends counts the attempts.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_outbox_undelivered` | gauge | `kind`: `trigger`, `message`, `webhook`, `tracker`, `trace` | Rows not yet delivered or dropped, those waiting to be retried included. The leader reports it |
| `jidoka_outbox_oldest_due_seconds` | gauge | `kind` | How long ago the row that waited longest for a worker became due, `0` when none is due. A row a worker holds, or one waiting for its retry, is not due. The leader reports it |
| `jidoka_outbox_attempts_total` | counter | `kind`, `outcome` (`delivered`, `failed` when tried again later, `dropped` when undeliverable) | Attempts to deliver a row |

### The services that Jidoka calls

Each process times the calls that it makes. Jidoka measures a new forge or tracker under the same
names.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_forge_call_seconds` | histogram | `service` (the forge's kind, `github` or `forgejo`), `operation` (the call, such as `find_pr`, `merge` or `comment`), `outcome` | Seconds a call to a forge took |
| `jidoka_tracker_call_seconds` | histogram | `service` (the tracker, `linear`, `github` or `forgejo`), `operation` (such as `assignments` or `finish`), `outcome` | Seconds a call to an issue tracker took |
| `jidoka_collector_call_seconds` | histogram | `service` (`otlp`), `operation` (`export`), `outcome` | Seconds a post of spans to the OTLP collector took |

The `outcome` of a call is one of these values:

| Value | Meaning |
| --- | --- |
| `ok` | The call succeeded |
| `canceled` | The call was cancelled |
| `not_found` | The object does not exist, or the service hides it from Jidoka |
| `rate_limited` | The service asked Jidoka to slow down |
| `transient` | A retry can succeed, such as after a timeout, a network failure, an outage or an expired credential |
| `permanent` | The service refused the call and will refuse it again |
| `conflict` | The call conflicted with the state of the object |
| `error` | A failure that the adapter did not classify |

### The database and the process

Each process reports its own.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `jidoka_db_connections_open` | gauge | | Connections to the database this process has open |
| `jidoka_db_connections_in_use` | gauge | | Of them, the ones in use |
| `jidoka_db_connections_idle` | gauge | | Of them, the idle ones |
| `jidoka_db_connections_max` | gauge | | The most connections this process may open, `0` for no limit. It is `1` on SQLite |
| `jidoka_db_connection_waits_total` | counter | | Times this process waited for a free connection |
| `jidoka_db_connection_wait_seconds_total` | counter | | Seconds this process waited for a free connection, in all |
| `go_goroutines`, `go_threads`, `go_info`, `go_memstats_heap_alloc_bytes`, `go_memstats_next_gc_bytes`, `go_memstats_sys_bytes` | gauge | `go_info` has `version` | The Go runtime, under the names the Prometheus Go client gives them |
| `process_cpu_seconds_total` | counter | | CPU time this process has spent |
| `process_start_time_seconds`, `process_max_fds` | gauge | | When the process started, and how many files it may open |
| `process_resident_memory_bytes`, `process_open_fds` | gauge | | Resident memory and open files. Only Linux reports them |

The pool figures leave out the connections that DBOS opens for the job workflows, which keep a pool
of their own.

### Which metric names the cause

When work is slow, these metrics say where the cause is:

- A high `jidoka_api_request_seconds`, with `jidoka_db_connection_waits_total` rising, is the
  database.
- A high or failing `jidoka_forge_call_seconds` or `jidoka_tracker_call_seconds` is the service.
  A rise in `rate_limited` is the service asking Jidoka to slow down.
- A growing `jidoka_outbox_oldest_due_seconds` with neither is the leader, which does not keep up.
- When runs wait for runners, `jidoka_oldest_queued_run_age_seconds`, and
  `jidoka_runner_slots_used` against `jidoka_runner_slots`, say why.

## How it works

### Traces

Jidoka posts spans to `<endpoint>/v1/traces`, or to the endpoint as written when its path already
ends in `/v1/traces`. Jidoka builds the spans after the fact from what it stored, and sends them
through the outbox. A collector that is down delays spans and loses none, and a control plane
restart does not cut a trace.

- Jidoka sends a run's spans when the run ends. It sends the job's span when the job reaches
  `done`, `failed` or `cancelled`.
- It does not send a run that is cancelled while it runs.
- Each step's environment has the step's span as `TRACEPARENT`, so a tool that traces itself joins
  the job's trace.
- While no endpoint is set, a traced job's spans wait, and Jidoka sends them once one is set.

A request that takes longer than 10 seconds fails, and Jidoka retries it with a growing delay. A
failed export shows under **Not delivered** on the job page. A collector's 4xx answer other than
408 and 429, such as a refused API key, ends the row and keeps the answer. Jidoka does not follow
a redirect. [ADR 0011](adr/0011-job-traces-from-the-outbox.md) has the design.

### Metric labels and the leader

Each control plane process serves `GET /metrics` on `telemetry.metrics_listen`, in every role. The
listener serves nothing else, and `/metrics` on `server.listen` never serves metrics. With
`JIDOKA_METRICS_TOKEN` set, a scrape needs `Authorization: Bearer <token>`, or it gets 401.
[ADR 0029](adr/0029-metrics-are-scraped-from-a-listener-of-their-own.md) has the design.

A label never holds a job ID, run ID, branch, host, user, error text or text that a model wrote.
Jidoka's code fixes most values. Some names come from outside the code. A pipeline's or a step's
name comes from the factory files. A harness, a model or a repository comes from a runner's report
or a job. Each process takes the first of these that it sees, up to these numbers:

| Label | Most names |
| --- | --- |
| `pipeline` | 100 |
| `step` | 200 |
| `harness` | 20 |
| `model` | 50 |
| `repository` | 200 |

The process reports any name after those as `other`. It does the same for a name that is longer
than 64 characters or holds a space. Only a counter carries `repository`, because a histogram's
buckets for each repository would be too many series.

The process that commits a fact records it once the transaction commits. A runner's second report
of a run, which the store refuses, counts nothing. A crash between the commit and the count loses
that one observation. Insights and the database hold the exact figures, and the metrics are for
charts and alerts.

Only the process that holds the leader lease reports the figures about the whole database: the
queue, the runners and the outbox's backlog. Replicas then do not count the database twice. The
leader reads them every 15 seconds, so a scrape never touches the database. It stops reporting
them when it loses the lease. Sum them across processes, or take `max`, because only one process
has them at a time.

`jidoka_run_claim_seconds` counts the time that a run waits for a free slot. The claim latency
objective in [docs/slo.md](slo.md) ends when the runner's executor receives the run. The load
harness always has a free slot, so in a busy deployment the metric is higher than the objective
measures.

### Rebuilding and importing

`rebuild-projections` and `import-events` open the database directly, as the
[token and user commands](people.md) do.

`import-events` writes each job's log into a database that does not have the job. It builds the
job's row and touches from the log, as `rebuild-projections` does. Before it writes any log, it
checks every log:

- The log's `seq` runs from 1 with no gap.
- The log's last event carries the job.

A second import of the same logs changes nothing. An import sends nothing.

## Limits

- Traces are off by default. A job created while they are off is never traced. A job created while
  they are on keeps its trace if you turn them off.
- `rebuild-projections` skips a job whose log was written before events carried the job.
- `export-events` fails on a job with no events, and then writes nothing.
- `import-events` fails on a job that the database has with a different log, and leaves that job
  as it is.
- A job's entries and runs are not in its log. After an import, the job page shows the job without
  them.
- Loopback is no boundary for metrics. Agent steps on a local runner, and in the Docker image,
  share the network with the control plane.
- Jidoka does not report how much of a rate limit is left. `gh` prints no response headers unless
  asked for them. Each GitHub App installation has a budget of its own. Forgejo sends no rate limit
  headers.
