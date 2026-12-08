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
  it through the balancer and times its marker.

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

Measured on an Apple Silicon Mac against PostgreSQL 16 in Docker, with a one-minute hold, or 10 s and 30 s for the two smaller sizes.

| Runs at once | Runners × slots | Claim p95 | Delivery p95 | Peak running | Jobs a day |
| --- | --- | --- | --- | --- | --- |
| 50 (2 runs) | 5 × 10 | 0.47 s, 0.87 s | 1.0 s, 1.0 s | 50 | 335,000 to 354,000 |
| 300 (2 runs) | 15 × 20 | 6.2 s, 7.0 s | 3.5 s, 4.1 s | 300 | 610,000 to 640,000 |
| 1,000 (2 runs) | 50 × 20 | 79 s, 91 s | 3 of 100 watchers saw their event | 647, 531 | 470,000 to 530,000 |

Throughput meets its objective at every size. Every run lasts its whole hold, so these figures show
how fast the plane moves a burst, not a day of steady work. 10,000 jobs a day is one job every 8.6 s.

Claim latency and event delivery miss their objectives from a few hundred runs up:

- **Claims queue behind one job lock** ([#180](https://github.com/LeonBerner/jidoka/issues/180)).
  Every runner tries to claim the same oldest queued run and locks its job row. At 300 runs,
  PostgreSQL spent 72 s of query time waiting on those locks, about 13 lock attempts for each run.
- **Streams reset at 1,000 runs** ([#181](https://github.com/LeonBerner/jidoka/issues/181)). Runner
  streams and `WatchJob` streams end early, so runners lose the slots they offered and watchers
  miss events.

The scheduled run stays red until both are fixed.
