# Runner protocol

A runner talks to the control plane through one Connect service, `jidoka.runner.v1.RunnerProtocol`.
The runner always dials out, so it needs no inbound route. This page is the specification. The
Go types are in [`api/runner/v1`](../api/runner/v1), and `api/runner/v1/testdata/*.json` pins the
JSON of every message.

The control plane and its runners ship together. The protocol has no version negotiation
([ADR 0002](adr/0002-no-backward-compatibility.md)), so upgrade both at once.

## Procedures

| Procedure | Kind | Request | Response |
| --- | --- | --- | --- |
| `/api/jidoka.runner.v1.RunnerProtocol/Connect` | Bidirectional stream | `RunnerMessage` stream | `ControlMessage` stream |
| `/api/jidoka.runner.v1.RunnerProtocol/Exchange` | Unary | `ExchangeRequest` | `ExchangeResponse` |
| `/api/jidoka.runner.v1.RunnerProtocol/RefreshToken` | Unary | `RefreshTokenRequest` | `RefreshedToken` |

`Connect` is the normal path. `Exchange` is the fallback for a network that cannot hold a
stream. `RefreshToken` gives a running step a new forge token.

## Transport

- Every call uses the [Connect protocol](https://connectrpc.com/docs/protocol) with the JSON
  codec: `Content-Type: application/json` for a unary call and `application/connect+json` for
  the stream. Messages are the JSON objects below, not protobuf JSON.
- `Connect` needs HTTP/2. Over `http://`, the runner uses HTTP/2 with prior knowledge (h2c),
  which `jidoka start` accepts. Over `https://`, the runner and the server agree on HTTP/2 with
  TLS ALPN. A server or proxy that speaks only HTTP/1.1 refuses the stream.
- `Exchange` and `RefreshToken` work over HTTP/1.1 and HTTP/2.
- Errors are Connect errors. A runner reads the code, not the HTTP status.

## Authentication

Every call sends `Authorization: Bearer <runner token>`. The control plane ignores cookies on
these procedures.

| Case | Code |
| --- | --- |
| No token, or a token the control plane does not know | `unauthenticated` |
| A token that is not a runner token | `permission_denied` |
| A legacy token with no role, on a public deployment | `permission_denied` |

A runner that gets `unauthenticated` logs the refusal once and tries again as
[Reconnecting](#reconnecting) says.

The token's name is the runner's name. A runner can act only on runs that the control plane
assigned to that name.

An open stream checks its token again every 5 seconds. When someone revokes or replaces the
token, the stream ends with `unauthenticated` or `permission_denied`.

## Messages

### Hello

`Hello` says what the runner is. It is the first message on a stream, and the `hello` of every
`ExchangeRequest`.

| Field | Type | Meaning |
| --- | --- | --- |
| `harnesses` | string array | `steps`, and every agent harness the runner found when `probed` is true |
| `labels` | string array | Host labels that pipelines and jobs select with `runs_on` |
| `isolation` | string | How strongly the runner keeps a run from its host: `none`, `process`, `container`, `gvisor` or `microvm`, weakest first. The runner gets only runs whose pipeline's `isolation` is no stronger. A hello without it, or with a level the control plane does not know, counts as `none`. |
| `probed` | bool | The runner looked for its harnesses. When false, it takes a run for any agent. |
| `kind` | string | `local`, `docker`, `docker (runsc)` or `kubernetes` for Jidoka's own runners, or a name another runner gives itself, shown on the fleet page |
| `slots` | int | How many runs the runner executes at once |
| `warm_workspaces` | bool | The runner keeps [warm workspaces](#warm-workspaces) |

### RunnerMessage

A `RunnerMessage` sets exactly one field.

| Field | Body | Meaning |
| --- | --- | --- |
| `hello` | `Hello` | Opens a stream. It is valid only as the first message. |
| `ready` | `{}` | One slot is free. The runner asks for one run. |
| `heartbeat` | `{"run_id"}` | Renews the lease on a run the runner holds |
| `events` | `{"run_id", "events"}` | The run's next events, in sequence order |
| `completion` | `Completion` | Ends a run. Its `run_id` names the run. |

`events` holds at most 128 `RunEvent` objects and 512 KiB in all. A `RunEvent` has `sequence`,
`time`, `type`, and optionally `stream`, `message`, `encoding` and `data`. Sequences increase
by one from 1 within a run.

`Completion` carries the run's end state, report, stage results, and token and cost totals. It can
also carry a patch, a checkpoint, a gate step, the linked jobs that its trigger steps ask for, and
the branch's change.
[`completion.json`](../api/runner/v1/testdata/completion.json) shows every field. `state` is
`succeeded`, `failed`, `cancelled`, `timed_out` or `waiting`. `stages` holds one `StageResult` for
each step of the run, in order and named after the step, and a step that never ran is `skipped`.
`failed_step` names the step that failed or timed out.
`lesson_groups` is what a run that succeeded left in `$JIDOKA_DIR/lessons-groups.json`. A lessons
pass's agent groups its evidence into lessons there. The control plane reads it only from a run of a
pipeline with a step whose whole command is `jidoka lessons plan`. Such a run carries the pass's
input among its files, as `prompts/lessons-input.json`.
`route` is what the run's agent left in `$JIDOKA_DIR/route.json`. The runner reads it once the run's
steps end, however the run ended. It holds the playbook and each principle by name and title, the
reason and the checks. Or, in `invalid` alone, it says why the file is not valid. A run that left
none sends no `route`. The control plane refuses a completion whose route names no playbook and
gives no reason, does both, or is larger than 64 KiB.
`check_cause` is the cause that ended a run with `failed_check`. It holds the `cause`
(`fails_on_base`, `flaky` or `unknown`), a one-sentence `evidence` and the `paths` that the failure
is in. The runner masks secrets in it and drops a path that names one. The control plane refuses a
completion whose cause is not one of the four. It also refuses one whose cause has no evidence or
more than 500 characters of it. It also refuses one whose cause names more than 20 paths, or a path
that is not a clean path inside the repository. It acts on the cause only for a run that it sent to
fix a check.
`reviews` are the reviews that the run's steps left in `$JIDOKA_DIR/review.json`, oldest first,
however the run ended. Each one holds the step, the commit it judged, the verdict, the summary and
the findings. The runner looks after each step. When `first-review.json` or `review.json` later
holds the same review with other `addressed` or `reason` marks, the runner reports those marks. It
masks secrets in every text before it cuts the text. The control plane refuses a completion with
more than 16 reviews or more than 64 KiB of them. It also refuses one with a review that has no
step, an unknown verdict or a head that is not a full commit SHA. It gives the reviews to the job's
later runs among their files, as `prompts/review-history.json`. No merge depends on them.
`holdout` is what `jidoka holdout` left in `$JIDOKA_DIR/holdout.json`. The runner reads it once the
run's steps end, however the run ended. It holds the pull request that the held-out files came from,
the files and the command. It also holds the command's exit code, whether it passed, and the end of
its output, at most 16 KiB.
A run that left none, or none that is valid, sends no `holdout`. The control plane refuses a
completion whose holdout is not one that `jidoka holdout` could write. It keeps the holdout only
from an eval job's merge gate run.
`push_held` is what `jidoka push` left in `$JIDOKA_DIR/push-held.json` when the push guard held the
failed step's push: 1 to 20 `findings`, each of at most 400 bytes. A step that did not fail, or left
none that is valid, sends no `push_held`. The control plane refuses a completion whose `push_held`
breaks these limits, and never retries a failed run that has one.
`usage_limit` is the usage limit that stopped the failed step, which exited with status 75. It holds
the `harness` that hit it, the `kind` of limit, when it `resets_at`, and the `source` of that time
(`event`, `message`, `probe` or `step`). The runner reads it from the `usage_limit` in the step's
`usage.json`, which `jidoka agent` writes. Otherwise the runner reads the RFC 3339 time in
`$JIDOKA_DIR/retry-at`. A step that exited otherwise, or left a time that has passed or none, sends
no `usage_limit`. The `harness` and `kind`, when set, are words of at most 64 bytes, and the control
plane refuses a completion with any other. The control plane waits for the limit to reset, and then
resumes the job at the failed step.
`triggers` has one entry for each trigger step the run carried out, with the step's name in `step`.
A trigger step with `pipeline` reports that pipeline and its `vars`. A trigger step with `from`
reads that file in `$JIDOKA_DIR` and reports its entries in `jobs`. Each entry has a `repo` and a
`prompt`. It can also have a `title`, a `pipeline` and `vars`. In `on_pr` and `on_merge`, it can
hold entries of the same shape that start when that job's pull request opens or merges. The file is
a JSON array of such entries and nothing else. The runner reads it as it reads every other control
file: a regular file of at most 64 KiB. An empty list passes and reports no jobs. A file that is
missing, is not such a list or has more than `max` entries, counting those under `on_pr` and
`on_merge`, fails the step.
A step wrote the file, so the control plane trusts none of it. It checks every entry, at any depth.
It starts no linked job of the run when an entry names a repository other than the job's own or a
project whose home repository that is. It starts none when an entry names a pipeline that is not in
the step's `pipelines`, or inputs that the pipeline does not take. It also starts none when there
are more than `max` entries. The run then fails at the trigger step.
`over_budget` says that a step went past a [budget](factory.md#budgets) and failed the run there. It
holds the `scope`: `step` for the step's own budget, or `job` for what the request's `budget` left.
It also holds the `unit` (`tokens` or `usd`), the `limit`, what was `spent` against it, and the
`step`. A `job`
cap is in terms of the request's `budget`, and the control plane restates it against the job's whole
budget. The control plane refuses a completion whose `over_budget` has another scope or unit, or an
amount below zero. It never retries a run that has one.
`warm` says how a run whose request had `warm` started, as [Warm workspaces](#warm-workspaces) says.

### ControlMessage

A `ControlMessage` sets exactly one field.

| Field | Body | Meaning |
| --- | --- | --- |
| `welcome` | `{}` | Answers a stream's `hello`. The stream holds. |
| `run` | `RunRequest` | A run assigned to the runner, for one of its `ready` messages |
| `cancel` | `{"run_id"}` | Stop the run |
| `ack` | `Ack` | Answers one `events` or `completion` message |

[`run_request.json`](../api/runner/v1/testdata/run_request.json) shows every field of a
`RunRequest`. A `run_id` is `run_` and 24 hex characters, and names the run's files on the runner. A
runner never takes a run whose ID is not one. The control plane sets `head_sha` only on a [merge
gate run](adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md): the full commit SHA of the pull
request head that the run judges. The runner gives it to steps as `JIDOKA_HEAD_SHA`, refuses a value
that is not a full SHA, and saves no checkpoint for the run. The control plane sets `replay_pr` only
on an eval job's merge gate run. It is the number of the pull request that merged the work of the
job that the eval job replays. The runner gives it to steps as `JIDOKA_REPLAY_PR`. The control plane
sets `failed_check` only on a run that PR Steward sent to fix a failed check, and it names the
check. The runner gives it to steps as `JIDOKA_FAILED_CHECK`, and after each step it reads
`$JIDOKA_DIR/check-cause.json`. A valid cause other than `regression` ends the run there, with the
later steps `skipped`, a `no_change` report and the cause in `check_cause`. The runner names a file
that is not valid once in the run's log, and the run goes on. `push_guard` is the pipeline's push
guard, with its defaults filled in. The runner gives it to every step as JSON in
`JIDOKA_PUSH_GUARD`, over any value of its own. It gives the names of the secrets that it passes to
steps in `JIDOKA_SECRET_NAMES`. `push_allowed_by` is who allowed the push that was held. It goes
only to the step in `resume_from_step`, as `JIDOKA_PUSH_ALLOWED_BY`. `issue` names the issue that
the job works on, as its pull request links it (`#12`, `owner/repo#12` or a tracker's identifier
such as `ENG-123`). It is absent when the job works on no issue. The runner gives it to steps as
`JIDOKA_ISSUE`. `part_of` names, in the same forms, the issue that the job's work is a part of and
that its pull request must not close. That is the issue of the job that planned a [linked
job](factory.md#linked-jobs-from-a-file), or a planning job's own issue. A job with `part_of` has no
`issue`. `part_of` is absent when the job's repository is public and the planning job's repository
is not. The runner gives it to steps as `JIDOKA_PART_OF`. `parent_job_url` links a linked job's
parent in the web app, and is absent without a parent or a public URL. The runner gives it to steps
as `JIDOKA_PARENT_JOB_URL`. `started_by` is the person who started the job. It holds their `login`
on the repository's forge, the forge's no-reply `email` for the account, and `from`, how they
started it. It is absent when no person started the job, when they have no linked account there, and
for an eval job. The runner gives it to steps as `JIDOKA_STARTED_BY`, `JIDOKA_STARTED_BY_EMAIL` and
`JIDOKA_STARTED_FROM`. `warm` asks the runner to start the run from a [warm
workspace](#warm-workspaces). `prices` is the factory's [price table](factory.md#prices): each
model's `input`, `cached_input` and `output` price, in US dollars per million tokens. The runner
gives it to steps as JSON in `JIDOKA_PRICES`, so `jidoka agent` can price an agent whose harness
reports no cost. `budget` is what the job's [budget](factory.md#budgets) has left, in `tokens`,
`usd` or both. It is absent when nothing caps the job. A step's `budget` caps that step in this run.
The runner gives each step the smaller of the two, less what the run spent before it, as JSON in
`JIDOKA_BUDGET`. It adds up each step's usage when the step ends. It fails the run at the first step
past either cap, with `over_budget` in its completion.

A step in `steps` has `run`, `gate` or `trigger`. A `trigger` names a `pipeline` with its `vars`, or
a file in `from`. With `from`, it also names `pipelines`, the pipelines that an entry of that file
can ask for, and `max`, the most entries that the file can hold. The first of `pipelines` is the one
that an entry gets when it names none. The runner runs nothing for a trigger step: it reports what
the step asks for in the completion's `triggers`.

`read` lists the other repositories that the run can read. It holds its project's [home
repository](configuration.md#home-repositories). For a job whose repository is a home repository, it
holds the [projects](factory.md#the-projects-of-a-home-repository) that name it instead. A [linked
job of work planned in a home repository](factory.md#the-other-linked-jobs-of-the-same-work) gets
the home's other projects too.

| Field | Type | Meaning |
| --- | --- | --- |
| `repository` | string | Its name, as in `repository` |
| `commit` | string | The full SHA of the commit to read. The home repository always has one. A project has none, and a step clones the tip of its default branch |
| `home` | bool | It is the project's home repository. Steps get it as `JIDOKA_HOME_REPO`, `JIDOKA_HOME_REPO_DIR` and `JIDOKA_HOME_REPO_SHA`. The runner lists every other entry in `JIDOKA_READ_REPOS`, with a space between the names |
| `forge_kind`, `forge_api_url` | string | Its forge, which can be another than the job's |
| `token` | string | A token to read it with. Without one, the runner uses its own `GH_TOKEN`. The projects of one owner come with the same token |

The runner gives each `token` to git for that repository alone, and keeps it out of every file and
out of the run's output, as it does `forge_token`.

`unreadable` names the projects that the control plane left out of `read`. Either whoever the job
acts for cannot read them, or the control plane got no token for them. The runner gives them to
steps as `JIDOKA_UNREADABLE_REPOS`.

`siblings` is for a linked job of work planned in a home repository. It lists the work's other
linked jobs in repositories that the run can read: its own, or one in `read`.

| Field | Type | Meaning |
| --- | --- | --- |
| `job_id` | string | The job's ID, `j_` and 16 hex digits |
| `repository` | string | Its repository |
| `title` | string | Its title |
| `state` | string | Its state, such as `running`, `waiting` or `done` |
| `pull_request`, `pull_request_state` | number, string | Its pull request and whether it is `open`, `merged` or `closed`. Absent before it has one |
| `branch` | string | `jidoka/` and its ID while its pull request is open, absent otherwise |

The runner refuses a run with a sibling whose `job_id` has another form, whose `branch` is not
its own, or whose `repository` is no repository. It gives `siblings` to every step as JSON in
`JIDOKA_SIBLINGS`, which is empty for a run with none. It protects each clone of a sibling's
branch at `$JIDOKA_DIR/branches/<repository>/<branch>` as it does the clones of `read`.

`Ack` has these fields:

| Field | Type | Meaning |
| --- | --- | --- |
| `run_id` | string | The run the answered message was for |
| `of` | string | `events` or `completion` |
| `cursor` | int | For `events`, the sequence of the last event the control plane has stored for the run |
| `error` | string | Empty when the control plane recorded the message |
| `retry` | bool | When `error` is set, sending the same message again may succeed |

## The stream

1. The runner opens `Connect` and sends `hello`.
2. The control plane records the runner on the fleet page and answers `welcome`. A runner that
   gets no `welcome` within 10 seconds treats the stream as failed. While the stream is open,
   the control plane records the runner again every 5 seconds, so the runner stays online.
3. The runner sends one `ready` for each free slot.
4. The control plane answers each `ready` with at most one `run`. It sends the `run` as soon as
   a run the runner can take is queued, so a runner never polls. A `ready` lasts only as long
   as its stream. After a reconnect, the runner sends `ready` again for each free slot.
5. While a run executes, the runner sends `heartbeat` for it every 30 seconds and `events`
   about once a second. Only one `events` message per run is unanswered at a time.
6. When the run ends, the runner sends its last `events`, then `completion`. It sends `ready`
   again when the slot is free.

Each message is independent of the others on the stream. The control plane can answer
messages for different runs out of order. It answers at most 16 `heartbeat`, `events` and
`completion` messages of a stream at once. It reads no more from the stream until it has
answered one.

### Leases and cancellation

Each run has a 10-minute lease. A `heartbeat` renews it. When a lease expires, the control
plane treats the runner as lost and the job's retry policy decides what happens next.

A runner that starts again after a crash may know the runs it lost. It can report each at once,
before its first `ready`: the `events` it had not sent, then a `completion` whose `state` is
`cancelled`. When nobody cancelled the run, the control plane treats that as a lost runner too, so
the job does not wait for the lease. Before the report, the runner stops whatever the run left
running, because the job's next run can start as soon as the control plane has the report. Jidoka's
local runner does this. The lease is the fallback for a runner that cannot report, or does not come
back.

The control plane sends `cancel` when someone cancels the run, or when the run is not active
or not this runner's. On the stream, the control plane sends `cancel` as soon as the run's job
changes. It also answers a `heartbeat` for such a run with `cancel`. A runner that gets
`cancel` stops the run, then still sends `events` and `completion`.

### Acknowledgements

- After an `ack` of `events`, the runner sends only events with a sequence above `cursor`.
- After an `ack` of `completion` with no `error`, the run is over. The runner deletes its files.
- After an `ack` with `retry` true, the runner sends the same message again, with backoff.
  `events` sent again start at the same sequence, and can carry events written since.
- After an `ack` with `retry` false, sending the message again cannot help. The runner logs
  the error and stops sending it.
- When the stream breaks before an `ack` arrives, the runner sends the message again on the
  next stream. The control plane records each event once by its sequence. A second
  `completion` for a run that has ended gets an `ack` with an `error` and `retry` false.

## The fallback

A runner uses `Exchange` when `Connect` fails and `Exchange` succeeds. That happens behind a
proxy that speaks only HTTP/1.1. The runner logs one line when it falls back.

`ExchangeRequest` has these fields:

| Field | Type | Meaning |
| --- | --- | --- |
| `hello` | `Hello` | The runner's `Hello`, in every request |
| `messages` | `RunnerMessage` array | The messages to send, never `hello` |
| `wait_millis` | int | How long the control plane can hold the call open for a run. The control plane caps it at 25,000. |

The control plane handles the messages in order. `ExchangeResponse.messages` holds its
answers: a `run` for each `ready` it could fill, a `cancel` for each `heartbeat` whose run
stops, and an `ack` for each `events` and `completion`.

When the request has a `ready`, no run is queued for the runner, and nothing else needs an
answer, the control plane holds the call for up to `wait_millis`. It answers as soon as a run
is queued, or with no messages when the time is up. This is a long poll.

The runner sends one waiting `Exchange` with one `ready` for each free slot. It sends
`heartbeat`, `events` and `completion` in their own `Exchange` with no wait. In the fallback,
`cancel` arrives only in the answer to a `heartbeat`.

## Reconnecting

A `ready` can fail. The stream may not open, it may break while the `ready` waits on it, or the
`Exchange` that carries the `ready` may fail. The runner then waits before it tries to reach the
control plane again. Each wait is a random time between half a step and the whole step. The
first step is 2 seconds, and each failed try doubles it, up to a minute. The random part spreads
out runners that lost the control plane at the same moment, such as when it restarted.

A runner's slots share the wait, so the runner makes one try per step, not one per slot. A try
opens a stream, or in the fallback sends an `Exchange` with no messages and no wait. The first
answer, a `welcome` or an `ExchangeResponse`, ends the wait. Each free slot then sends `ready`
again, and the next failure starts again at the first step.

A runner whose token the control plane refuses waits the same way.

The wait holds back only `ready`. The runner sends `heartbeat` on its own schedule. It sends
`events` and `completion` again as [Acknowledgements](#acknowledgements) says, so one of them
may open the next stream first.

## Token refresh

Before each step, a local runner calls `RefreshToken` with `{"run_id"}` and gets `{"token", "agent",
"read"}`. `agent` is a new `agent_token`, and is absent when the run has none. `read` holds a new
token for each repository in the run's `read`, by its name. When the answer's `read` leaves out a
repository, the run keeps the token that it has for it. An example is a project that whoever the job
acts for can no longer read. The run ignores a token for a repository that is not in its `read`. A
local runner calls `RefreshToken` for every run, with or without a `forge_token`. The control plane
first asks the forge whether whoever the job acts for can still write to the repository and read the
home repository.

| Case | Code |
| --- | --- |
| The control plane has no GitHub App | `not_found` |
| The run does not exist | `not_found` |
| The run is another runner's | `permission_denied` |
| Whoever the job acts for can no longer write to the repository, or read the home repository. The run has ended | `permission_denied` |
| The run is not running | `failed_precondition` |
| The forge did not answer | `unavailable` |

`not_found` lets the step start with the credentials the run has. After `permission_denied`,
`failed_precondition` or `unauthenticated` the step does not start, and the run fails. After any
other error, the runner asks again for two minutes. Then the step does not start either. A runner
that does not ask learns of a refusal from the `cancel` that answers its next `heartbeat`.

## Warm workspaces

A project can declare a setup, such as `npm ci && go mod download`, in `.jidoka/setup.yaml`. A
runner whose hello says `warm_workspaces` runs it once and keeps what it leaves, the project's
warm workspace. So later runs of the project start with the clone and what the setup installed
in place. The control plane sets a run's `warm` only for such a runner.

| Field | Type | Meaning |
| --- | --- | --- |
| `key` | string | The hex SHA-256 that names the warm workspace, read from the setup file and the files it lists as its key. A new key builds a new one. |
| `commit` | string | The default branch's tip the key was read at |
| `run` | string | The setup, a shell script |

A run with `warm` starts from a copy of the warm workspace for `key`: the workspace and the home its
setup left. A runner that keeps none for `key` builds one first. When the run names a repository,
the runner clones `repository` at `commit`. It runs `run` in the workspace, in the run's own
isolation. The setup runs with none of the run's secrets: no forge token and none of the variables
the runner passes to steps. A run's changes never reach the warm workspace. A setup that fails
leaves the run to start empty and report `cold`, never to fail. So does a warm workspace the runner
will not keep, such as one that holds a secret of the run, or cannot copy.

A completion's `warm` is `built` for a run that started from a warm workspace built for it. It is
`hit` for one that started from a warm workspace that the runner kept, and `cold` for one that
started empty. It is `hit`, `built` or `cold` for a run whose request had `warm`, and empty for one
without.

## Conformance

[`api/runner/conformance`](../api/runner/conformance) checks a runner against this page. For
each case, `conformance.Run` serves a fresh control plane. It calls a function that you give it
to start your runner against that control plane. It fails the case where what your runner sends
breaks a rule here. Each check quotes the sentence it holds the runner to. The local, Docker
and Kubernetes runners pass it, and so does the example runner.

A runner in Go can start from the runner SDK, [`api/runner/sdk`](../api/runner/sdk), which
speaks this protocol. You write an `Executor` that runs a run's steps, appends its events with
`EventLog` and returns its `Completion`. `sdk.Run` does the rest.
[`api/runner/sdk/example`](../api/runner/sdk/example) is such a runner, in under 150 lines.

A runner in another language runs the suite from a Go test that starts it as a process:

```go
func TestMyRunner(t *testing.T) {
	conformance.Run(t, conformance.Options{HeartbeatInterval: time.Second}, func(t *testing.T, target conformance.Target) {
		runner := exec.Command("./my-runner", "--control-plane", target.ControlPlane, "--heartbeat", "1s")
		runner.Env = append(os.Environ(), "RUNNER_TOKEN="+target.Token)
		if err := runner.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = runner.Process.Signal(os.Interrupt)
			_ = runner.Wait()
		})
	})
}
```

The runs it sends have shell steps such as `true`, `exit 3` and `sleep 120`. The cases of warm
workspaces run only for a runner whose hello says `warm_workspaces`, and send setups without a
repository. The cases of trigger steps run only when `conformance.Options.TriggerSteps` says that your
runner runs them and gives each step `JIDOKA_DIR`. Set `conformance.Options.SecretVariable` to a
variable that your runner passes to every step, and the suite checks that a setup does not get
it. Give your runner a short heartbeat interval for the test, and give the suite the same one.
With the spec's 30 seconds the suite takes minutes, and with 300 ms it takes about half a
minute.

## Example

A runner with one slot, on the stream. Each line is one message.

```text
runner  {"hello":{"harnesses":["steps","claude"],"isolation":"none","probed":true,"kind":"local","slots":1}}
plane   {"welcome":{}}
runner  {"ready":{}}
plane   {"run":{"run_id":"run_0123456789abcdef01234567","job_id":"j_0123456789abcdef", ...}}
runner  {"events":{"run_id":"run_0123456789abcdef01234567","events":[{"sequence":1, ...}]}}
plane   {"ack":{"run_id":"run_0123456789abcdef01234567","of":"events","cursor":1}}
runner  {"heartbeat":{"run_id":"run_0123456789abcdef01234567"}}
runner  {"completion":{"run_id":"run_0123456789abcdef01234567","state":"succeeded", ...}}
plane   {"ack":{"run_id":"run_0123456789abcdef01234567","of":"completion"}}
runner  {"ready":{}}
```

The same first run over the fallback, with `curl`:

```sh
curl -X POST -H "Authorization: Bearer $RUNNER_TOKEN" -H "Content-Type: application/json" \
	-d '{"hello":{"harnesses":["steps"]},"messages":[{"ready":{}}],"wait_millis":25000}' \
	http://127.0.0.1:7331/api/jidoka.runner.v1.RunnerProtocol/Exchange
```
