# Service level objectives

These are the objectives Jidoka's control plane is held to at the scale of
[#67](https://github.com/LeonBerner/jidoka/issues/67): 1,000 concurrent runs and 10,000 jobs a day
on PostgreSQL, with three or more API replicas. The load harness checks them, and fails when a run
misses one.

## Objectives

| Objective | Target | Measured from | Measured to |
| --- | --- | --- | --- |
| Claim latency | p95 ≤ 2 s | The run's `queued_at`, which the control plane stamps when it queues the run | The runner's executor receiving the run |
| Event delivery | p95 ≤ 3 s | The runner appending the event to its spool | A client that watches the job with `JobService/WatchJob` reading the event with `RunService/ListRunEvents` |
| Throughput | ≥ 10,000 jobs a day | The first `CreateJob` | The last job ending `done` |

A deployment that serves [metrics](configuration.md#metrics) reports `jidoka_run_claim_seconds`,
from `queued_at` to the committed claim. It is not the claim latency objective: it counts the wait
for a free slot, which the load harness never has, and it ends before the runner's executor gets
the run. The example alert rules in
[`deploy/monitoring/alerts.yaml`](../deploy/monitoring/alerts.yaml) alert on its p95 over 2 s, so
they fire when runners are full as well as when the control plane is slow.

The runner SDK sends a run's events once a second by default, so event delivery includes up to a
second of waiting on the runner before the control plane sees an event at all.

The control plane cannot measure event delivery itself. The objective starts on the runner, by the
runner's clock, and ends when a client reads the event from whichever replica it watches, after
the changes channel has woken that replica and its stream has waited up to 250 ms to batch
changes. Those hops cross machines and clocks, so a difference between two of their times would
include the clocks' skew. Only the load harness, whose fake runners and clients share one clock,
measures the objective. A deployment that serves metrics reports
`jidoka_run_event_batch_seconds` instead: from the process taking a batch of events from its
runner's stream to having stored it, the one hop whose two ends are on one clock. It leaves out
the time a batch waits on the network and in the stream before the process reads it.

## The load harness

`TestLoad` in [`internal/e2e/load_test.go`](../internal/e2e/load_test.go) runs one scheduler and
three API replicas, each with its own database handle, on a fresh PostgreSQL database behind a
round-robin HTTP/2 load balancer. Runners and clients reach the plane only through the balancer.

- **Fake runners.** 50 runners built on the [runner SDK](runner-protocol.md), sharing one slot for
  each run. Each run writes a marker event after 3 seconds and ends with no change after the hold,
  a minute by default. No step runs, so the harness measures the control plane alone.
- **Production intervals.** The plane checks schedules, trackers and pull requests, and gives
  live jobs a workflow, once a minute, as production does. The other e2e tests check every 20 ms,
  so they do not wait a minute between looks; under load that pace would spend the plane's CPU on
  scans of every live job and push up the latencies it measures.
- **Fake forge.** `internal/fakegh` stands in for GitHub.
- **Load.** 1,000 jobs started at once by 32 clients. Every tenth job gets a client that watches
  it through the balancer until its run ends, and times its marker.
- **Streams.** Each runner keeps the one stream it opens, and each watching client its job's
  stream, for the whole run. The harness fails when a runner opens a second stream or a watched
  job's stream ends before its run does.
- **Connections.** Each process keeps the PostgreSQL connections it opens, so a burst reuses them.
  The harness counts the connections PostgreSQL saw to the database (`pg_stat_database.sessions`)
  and fails when there are more than 32 for each process: Jidoka's pool, the connection its
  changes channel listens on, and the pool and setup connections of the durable orchestrator.

Run it against any PostgreSQL:

```sh
JIDOKA_LOAD=1 TEST_POSTGRES_URL=postgres://... go test -run '^TestLoad$' -v -timeout 20m ./internal/e2e
```

| Variable | Default | Sets |
| --- | --- | --- |
| `JIDOKA_LOAD_RUNS` | `1000` | Jobs started at once, each with one run |
| `JIDOKA_LOAD_RUNNERS` | `50` | Runners that share the slots |
| `JIDOKA_LOAD_HOLD` | `1m` | How long each run lasts |
| `JIDOKA_E2E_API_REPLICAS` | `3` | API replicas behind the balancer |
| `JIDOKA_LOAD_REPORT` | none | A file for the JSON report, with the plane's and runners' logs beside it |

Beside the objectives, the report gives each run's start, from its job's `created_at` to the
runner's executor receiving it, and how long the plane took to queue every run. The claim objective
starts at `queued_at`, so time the plane takes to queue a run shows only in the start.

The [Load workflow](../.github/workflows/load.yml) runs it every day at 04:17 UTC on a GitHub-hosted
runner with PostgreSQL 16. It puts the report in the run's summary and uploads it with the logs as
the `load-report` artifact. Start it by hand with other numbers from the Actions tab.

## Where Jidoka stands

Measured by the [Load workflow](../.github/workflows/load.yml) on a GitHub-hosted `ubuntu-24.04`
runner, as described above: 1,000 runs on 50 runners of 20 slots, three API replicas, a one-minute
hold and PostgreSQL 16 in a service container.

| Run | Commit | Claim p95 | Delivery p50 | Delivery p95 | Jobs a day |
| --- | --- | --- | --- | --- | --- |
| [2026-12-17](https://github.com/LeonBerner/jidoka/actions/runs/50179027228/attempts/1) | 43e5834 | 1.33 s | 1.01 s | 1.68 s | 1,108,000 |
| [2026-12-17, again](https://github.com/LeonBerner/jidoka/actions/runs/50179027228/attempts/2) | 43e5834 | 1.69 s | 1.17 s | 1.74 s | 1,053,000 |
| [2026-12-17, a third time](https://github.com/LeonBerner/jidoka/actions/runs/50179027228/attempts/3) | 43e5834 | 1.23 s | 1.01 s | 1.43 s | 1,173,000 |

Every objective holds. Every run lasts its whole hold, so these figures show how fast the plane
moves a burst, not a day of steady work. 10,000 jobs a day is one job every 8.6 s.

Before [#270](https://github.com/LeonBerner/jidoka/issues/270), the nightly run missed the
delivery objective every night it ran, from 2026-12-09 to 2026-12-17: delivery p95 was 3.7 s to
14.7 s, while claim p95 stayed between 0.2 s and 1.4 s. The figures this page gave then, 1.3 s and
1.4 s, came from an Apple Silicon Mac, which is several times faster than the hosted runner.
Timing each hop of an event on two cores of that Mac, to match the hosted runner, put almost all
of the delay between the runner sending a batch of events and the control plane reading it, 7 to
8 s at p95; every hop after it, the `NOTIFY` to the other replicas included, took under 0.3 s. A
runner's stream read the runner's messages in the same loop that looked for a run to give it,
after each change to any job. While 1,000 jobs were being created, the loop looked without a
break, and the events of runs already going waited behind it. A stream now hands out runs and
Cancels from a loop of its own. On the same two cores, delivery p95 went from 8.5 s and 9.3 s to
1.5 s, and the batch waits under 30 ms.

A claim locks the first job of a page of queued runs that no other claim holds (`FOR UPDATE SKIP
LOCKED`), so runners that claim at once take different runs instead of waiting on one job's row
([#180](https://github.com/LeonBerner/jidoka/issues/180)). Before that, the 1,000-run case had a
claim p95 of 26 s on an Apple Silicon Mac.

Before [#181](https://github.com/LeonBerner/jidoka/issues/181), every runner's stream and every
watched job's stream was reset about 30 s after its last message, in the middle of the hold. The
control plane gave each message a 30 s write deadline and left it set once the message was written,
and on HTTP/2 a deadline that passes resets the stream even while it sends nothing. The harness
missed it then, because a runner opened a new stream and a watching client stopped at the marker.
