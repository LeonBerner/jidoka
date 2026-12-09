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

The runner SDK sends a run's events once a second by default, so event delivery includes up to a
second of waiting on the runner before the control plane sees an event at all.

## The load harness

`TestLoad` in [`internal/e2e/load_test.go`](../internal/e2e/load_test.go) runs one scheduler and
three API replicas, each with its own database handle, on a fresh PostgreSQL database behind a
round-robin HTTP/2 load balancer. Runners and clients reach the plane only through the balancer.

- **Fake runners.** 50 runners built on the [runner SDK](runner-protocol.md), sharing one slot for
  each run. Each run writes a marker event after 3 seconds and ends with no change after the hold,
  a minute by default. No step runs, so the harness measures the control plane alone.
- **Fake forge.** `internal/fakegh` stands in for GitHub.
- **Load.** 1,000 jobs started at once by 32 clients. Every tenth job gets a client that watches
  it through the balancer until its run ends, and times its marker.
- **Streams.** Each runner keeps the one stream it opens, and each watching client its job's
  stream, for the whole run. The harness fails when a runner opens a second stream or a watched
  job's stream ends before its run does.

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

The [Load workflow](../.github/workflows/load.yml) runs it every day at 04:17 UTC on a GitHub-hosted
runner with PostgreSQL 16. It puts the report in the run's summary and uploads it with the logs as
the `load-report` artifact. Start it by hand with other numbers from the Actions tab.

## Where Jidoka stands

Measured on an Apple Silicon Mac against PostgreSQL 16 in Docker, with a one-minute hold, or 10 s for the smallest size.

| Runs at once | Runners × slots | Claim p95 | Delivery p95 | Peak running | Jobs a day |
| --- | --- | --- | --- | --- | --- |
| 50 (2 runs) | 5 × 10 | 0.10 s, 0.08 s | 1.0 s, 1.0 s | 50 | 363,000 to 366,000 |
| 300 (2 runs) | 15 × 20 | 0.05 s, 0.37 s | 1.0 s, 1.0 s | 300 | 398,000 to 404,000 |
| 1,000 (2 runs) | 50 × 20 | 0.09 s, 0.08 s | 1.3 s, 1.4 s | 1,000 | 1,124,000 to 1,140,000 |

Every objective holds at every size. Every run lasts its whole hold, so these figures show how fast
the plane moves a burst, not a day of steady work. 10,000 jobs a day is one job every 8.6 s.

A claim locks the first job of a page of queued runs that no other claim holds (`FOR UPDATE SKIP
LOCKED`), so runners that claim at once take different runs instead of waiting on one job's row
([#180](https://github.com/LeonBerner/jidoka/issues/180)). Before that, the 1,000-run case had a
claim p95 of 26 s on the same machine.

Before [#181](https://github.com/LeonBerner/jidoka/issues/181), every runner's stream and every
watched job's stream was reset about 30 s after its last message, in the middle of the hold. The
control plane gave each message a 30 s write deadline and left it set once the message was written,
and on HTTP/2 a deadline that passes resets the stream even while it sends nothing. The harness
missed it then, because a runner opened a new stream and a watching client stopped at the marker.
