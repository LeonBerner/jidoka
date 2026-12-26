# Runner protocol

A runner talks to the control plane through one Connect service,
`tsune.runner.v2.RunnerProtocol`. The runner always dials out, so it needs no inbound route. This
page is the specification. The Go types are in [`api/runner/v1`](../api/runner/v1), and
`api/runner/v1/testdata/*.json` pins the JSON of every message.

The control plane, its runners and the runner images ship together. The protocol has no version
negotiation ([ADR 0002](adr/0002-no-backward-compatibility.md)), so upgrade all of them at once.
The number in the name of the service is the revision of the protocol:

- An older runner gets `failed_precondition` for each call, with a message to update it. It gets no run.
- A newer runner gets `unimplemented` from an older control plane. It logs that both need the same
  version.
- A runner and an image of different revisions run no step. The run fails and names the cause.

## Write a runner

1. In Go, start from the runner SDK, [`api/runner/sdk`](../api/runner/sdk), which speaks this
   protocol. Write an `Executor` that runs a run's steps, appends its events with `EventLog` and
   returns its `Completion`. `sdk.Run` does the rest.
2. In another language, implement the messages and the rules on this page.
3. Write a Go test that runs the conformance suite against your runner, as
   [Conformance](#conformance) shows.
4. Run the test, and fix each rule that it says your runner breaks.

[`api/runner/sdk/example`](../api/runner/sdk/example) is a runner on the SDK, in under 150 lines.

## Procedures

| Procedure | Kind | Request | Response |
| --- | --- | --- | --- |
| `/api/tsune.runner.v2.RunnerProtocol/Connect` | Bidirectional stream | `RunnerMessage` stream | `ControlMessage` stream |
| `/api/tsune.runner.v2.RunnerProtocol/Exchange` | Unary | `ExchangeRequest` | `ExchangeResponse` |
| `/api/tsune.runner.v2.RunnerProtocol/RefreshToken` | Unary | `RefreshTokenRequest` | `RefreshedToken` |

`Connect` is the normal path. `Exchange` is the fallback for a network that cannot hold a stream.
`RefreshToken` gives a running step a new forge token.

## Transport

- Every call uses the [Connect protocol](https://connectrpc.com/docs/protocol) with the JSON
  codec. A unary call uses `Content-Type: application/json`, and the stream uses
  `application/connect+json`. Messages are the JSON objects on this page, not protobuf JSON.
- `Connect` needs HTTP/2. Over `http://`, the runner uses HTTP/2 with prior knowledge (h2c), which
  `tsune start` accepts. Over `https://`, the runner and the server agree on HTTP/2 with TLS ALPN.
  A server or a proxy that speaks only HTTP/1.1 refuses the stream.
- `Exchange` and `RefreshToken` work over HTTP/1.1 and HTTP/2.
- Errors are Connect errors. A runner reads the code, not the HTTP status.
- A runner follows no redirect, because its token is only for the address that it was given. It tries that
  address again as [Reconnecting](#reconnecting) says.
- The control plane answers 421 when the URL names
  [a host that it does not answer to](runners.md#the-address-of-the-control-plane). It answers 403 to
  a call with the `Origin` or the `Sec-Fetch-Site` of another origin. A runner sends neither header.

## Authentication

Every call sends `Authorization: Bearer <runner token>`. The control plane ignores cookies on
these procedures.

| Case | Code |
| --- | --- |
| No token, or a token the control plane does not know | `unauthenticated` |
| A token that is not a runner token | `permission_denied` |

A runner that gets `unauthenticated` logs the refusal once, and tries again as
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
| `isolation` | string | How strongly the runner keeps a run from its host: `none`, `process`, `container`, `gvisor` or `microvm`, weakest first. The runner gets only runs whose pipeline's `isolation` is no stronger. A hello without it, or with a level the control plane does not know, counts as `none` |
| `probed` | bool | The runner looked for its harnesses. When false, it takes a run for any agent |
| `kind` | string | `local`, `docker`, `docker (runsc)` or `kubernetes` for Tsune's own runners, or a name that another runner gives itself. The fleet page shows it |
| `slots` | int | How many runs the runner executes at once |
| `warm_workspaces` | bool | The runner keeps [warm workspaces](#warm-workspaces) |

### RunnerMessage

A `RunnerMessage` sets exactly one field.

| Field | Body | Meaning |
| --- | --- | --- |
| `hello` | `Hello` | Opens a stream. It is valid only as the first message |
| `ready` | `{}` | One slot is free. The runner asks for one run |
| `heartbeat` | `{"run_id"}` | Renews the lease on a run that the runner holds |
| `events` | `{"run_id", "events"}` | The run's next events, in sequence order |
| `completion` | `Completion` | Ends a run. Its `run_id` names the run |

`events` holds at most 128 `RunEvent` objects and 512 KiB in all. A `RunEvent` has `sequence`,
`time`, `type`, and optionally `stream`, `message`, `encoding` and `data`. Sequences increase by
one from 1 within a run.

### Completion

`Completion` carries the run's end state, report, stage results, token and cost totals. It can
also carry a patch, a checkpoint, a gate step, the linked jobs that its trigger steps ask for, and
the branch's change. [`completion.json`](../api/runner/v1/testdata/completion.json) shows every
field.

| Field | Meaning |
| --- | --- |
| `state` | `succeeded`, `failed`, `cancelled`, `timed_out` or `waiting` |
| `gate_step`, `checkpoint` | A `waiting` run sends the gate that paused it and the checkpoint that the job goes on from. With no checkpoint, or at a step that is not a gate of the pipeline, the run fails |
| `stages` | `stages` holds one `StageResult` for each step of the run, in order and named after the step. A step that never ran is `skipped` |
| `failed_step` | `failed_step` names the step that failed or timed out |
| `route` | See [Route](#route) |
| `check_cause` | See [Check cause](#check-cause) |
| `reviews` | See [Reviews](#reviews) |
| `holdout` | See [Held-out tests](#held-out-tests) |
| `push_held` | See [Held push](#held-push) |
| `usage_limit` | See [Usage limit](#usage-limit) |
| `triggers` | See [Triggers](#triggers) |
| `over_budget` | See [Over budget](#over-budget) |
| `warm` | How a run whose request had `warm` started, as [Warm workspaces](#warm-workspaces) says |

#### Checkpoint

A checkpoint is the change of the job and some control files, at most 4 MiB in all.

| Field | Meaning |
| --- | --- |
| `failed_step` | The step that failed, or the gate |
| `head_sha` | The commit that the workspace is on |
| `patch` | Each commit of the job, parents first, in base64. It has the form below |
| `worktree` | The changes not committed, as `git diff --binary --full-index` writes them, in base64 |
| `tree` | The Git tree of `head_sha` with `worktree` applied |
| `base_ref`, `base_sha` | The base branch and where the job left it, for a person to read |
| `control_files` | The control files by name |
| `start` | Where the work starts, when that is not the tip of the base branch. It has the `base_branch`, the `sha` and how many commits the work is `behind`. That is 0 when a shallow clone cannot count them. Without a `sha`, the work has no history in common with the base branch |
| `allowed_secrets` | A hash of each secret that a person allowed, so that a later run does not stop at it |

A commit in `patch` has this form:

```text
From <ID of the commit> Mon Sep 17 00:00:00 2001
Object: "<the raw commit object, quoted as a Go string>"

---
<the diff from the tree of its parent, or from the empty tree>
```

A merge has one diff for each parent, in the order of its `Object`. A line with the parent comes before
each diff, also before an empty one. When the parent is a commit of the base branch, as the `checkout` step
found it, the line ends with the name of that branch:

```text
---
Parent: <ID of the first parent>
<the diff from the tree of the first parent>
Parent: <ID of the second parent> main
<the diff from the tree of the second parent>
```

A gate shows these diffs. The next run applies the same diffs, and makes each commit again from its
`Object`. It then compares the IDs with the names of the commits, `head_sha` and `tree`. It runs no
step when one differs, or when a commit has no `Object` or the checkpoint no `tree`. A runner in
another language must do the same.

#### Route

`route` is what the run's agent left in `$TSUNE_DIR/route.json`. The runner reads it once the
run's steps end, whatever way the run ended. It holds the playbook and each principle by name
and title, the reason and the checks. When the file is not valid, `invalid` alone says why. A run
that left no file sends no `route`.

The control plane refuses a completion whose route names no playbook and gives no reason, or does
both. It also refuses a route larger than 64 KiB.

#### Check cause

`check_cause` is the cause that ended a run with `failed_check`. It holds the `cause`
(`fails_on_base`, `flaky` or `unknown`), a one-sentence `evidence`, and the `paths` that the
failure is in. The runner masks secrets, and drops a path that names one.

The control plane refuses a completion with a cause that is not one of the four. It also refuses
one with no evidence, more than 500 characters of evidence, or more than 20 paths. A path that is
not a clean path inside the repository is refused too. The control plane acts on the cause only
for a run that it sent to fix a check.

#### Reviews

`reviews` are the reviews that the run's steps left in `$TSUNE_DIR/review.json`, oldest first,
whatever way the run ended. Each has the step, the commit it judged, the verdict, the summary and
the findings. The runner looks after each step. When `first-review.json` or `review.json` later
holds the same review with other `addressed` or `reason` marks, the runner reports those marks. It
masks secrets in every text before it cuts the text.

The control plane refuses a completion with more than 16 reviews, or more than 64 KiB of them. It
also refuses a review with no step, an unknown verdict, or a head that is not a full commit SHA.
It gives the reviews to the job's later runs among their files, as `prompts/review-history.json`.
No merge depends on them.

#### Held-out tests

`holdout` is what `tsune holdout` left in `$TSUNE_DIR/holdout.json`. The runner reads it once the
run's steps end, whatever way the run ended. It holds the pull request that the held-out files came
from, the files, the command, its exit code, and whether it passed. It also holds the end of the
command's output, at most 16 KiB.

A run that left no valid file sends no `holdout`. The control plane refuses a completion whose
holdout is not one that `tsune holdout` could write. It keeps the holdout only from an eval job's
merge gate run.

#### Held push

`push_held` is what `tsune push` left in `$TSUNE_DIR/push-held.json` when the push guard held
the failed step's push. It holds 1 to 20 `findings`, each of at most 400 bytes. A step that did
not fail, or left no valid file, sends no `push_held`. The control plane refuses a completion
whose `push_held` breaks these limits, and never retries a failed run that has one.

#### Usage limit

`usage_limit` is the usage limit that stopped the failed step, which exited with status 75. It
holds the `harness` that hit the limit, the `kind` of limit and when it `resets_at`. It also holds
the `source` of that time: `event`, `message`, `probe` or `step`.

The runner reads it from the `usage_limit` in the step's `usage.json`, which `tsune agent`
writes. Without that, it reads the RFC 3339 time in `$TSUNE_DIR/retry-at`. A step that exited
otherwise, or left no time or a time in the past, sends no `usage_limit`.

The `harness` and `kind`, when set, are words of at most 64 bytes. The control plane refuses a
completion with any other. It waits for the limit to reset, and then resumes the job at the
failed step.

#### Triggers

`triggers` has one entry for each trigger step that the run carried out, with the step's name in
`step`. A trigger step with `pipeline` reports that pipeline and its `vars`.

A trigger step with `from` reads that file in `$TSUNE_DIR` and reports its entries in `jobs`.
Each entry has a `repo` and a `prompt`, and optionally a `title`, a `pipeline` and `vars`. Its
`on_pr` and `on_merge` hold entries of the same shape, which start when that job's pull request
opens or merges.

The file is a JSON array of such entries and nothing else. The runner reads it as it reads every
other control file: a regular file of at most 64 KiB. An empty list passes and reports no jobs. A
file that is missing, is not such a list or has more than `max` entries, counting those under
`on_pr` and `on_merge`, fails the step.

A step wrote the file, so the control plane trusts none of it. It starts no linked job of the
run in each of these cases, and the run then fails at the trigger step:

- An entry names a repository other than the job's own, or than a project whose home repository
  is the job's own.
- An entry names a pipeline that is not in the step's `pipelines`.
- An entry, at any depth, gives inputs that its pipeline does not take.
- The file has more than `max` entries.

#### Over budget

`over_budget` says that a step went past a [budget](budgets.md) and failed the run there.

| Field | Meaning |
| --- | --- |
| `scope` | `step` for the step's own budget, `job` for what the request's `budget` left |
| `unit` | `tokens` or `usd` |
| `limit` | The cap. A `job` cap is in terms of the request's `budget`, and the control plane restates it against the job's whole budget |
| `spent` | What the run spent against the cap |
| `step` | The step that went past it |

The control plane refuses a completion whose `over_budget` has another scope or unit, or an amount
below zero. It never retries a run that has one.

### ControlMessage

A `ControlMessage` sets exactly one field.

| Field | Body | Meaning |
| --- | --- | --- |
| `welcome` | `{}` | Answers a stream's `hello`. The stream holds |
| `run` | `RunRequest` | A run assigned to the runner, for one of its `ready` messages |
| `cancel` | `{"run_id"}` | Stop the run |
| `ack` | `Ack` | Answers one `events` or `completion` message |

### RunRequest

[`run_request.json`](../api/runner/v1/testdata/run_request.json) shows every field of a
`RunRequest`. A `run_id` is `run_` and 24 hex characters, and names the run's files on the
runner. A runner never takes a run whose ID is not one.

The runner gives many fields to each step as a variable. Where the table names no variable, the
field has none.

| Field | Variable | Meaning |
| --- | --- | --- |
| `start_sha` | `TSUNE_START_SHA` | Set only on the runs of a [forked job](run-api.md#fork-a-job): the full commit SHA that its new branch starts from. The runner refuses a value that is not a full SHA |
| `head_sha` | `TSUNE_HEAD_SHA` | Set only on a [merge gate run](adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md): the full commit SHA of the pull request head that the run judges. The runner refuses a value that is not a full SHA, and saves no checkpoint for the run |
| `pull_request` | `TSUNE_PR` | The number of the pull request that the job recorded. Absent while the job has none. `tsune pr open` and `tsune merge` read that pull request, and use it only while its head is the branch of the job |
| `replay_pr` | `TSUNE_REPLAY_PR` | Set only on an eval job's merge gate run: the number of the pull request that merged the work of the job that the eval job replays |
| `failed_check` | `TSUNE_FAILED_CHECK` | Set only on a run that PR Steward sent to fix a failed check. It names the check, as [Fixing a failed check](#fixing-a-failed-check) says |
| `push_guard` | `TSUNE_PUSH_GUARD` | The pipeline's push guard, with its defaults filled in, as JSON. It goes to every step, over any value of the runner's own. The runner also gives the names of the secrets that it passes to steps in `TSUNE_SECRET_NAMES` |
| `push_allowed_by` | `TSUNE_PUSH_ALLOWED_BY` | Who allowed the push that was held. It goes only to the step in `resume_from_step` |
| `push_allowed` | None | The findings of that push, which the person saw. A later gate of the run does not stop at a secret that they name |
| `issue` | `TSUNE_ISSUE` | The issue that the job works on, as its pull request links it: `#12`, `owner/repo#12` or a tracker's identifier such as `ENG-123`. Absent when the job works on none |
| `part_of` | `TSUNE_PART_OF` | In the same forms, the issue that the job's work is a part of, and that its pull request must not close. See [Part of an issue](#part-of-an-issue) |
| `job_url` | `TSUNE_JOB_URL` | A link to the job in the web app. Absent for an eval job, and without a public URL |
| `parent_job_url` | `TSUNE_PARENT_JOB_URL` | A link to a linked job's parent in the web app. Absent without a parent or a public URL |
| `started_by` | `TSUNE_STARTED_BY`, `TSUNE_STARTED_BY_EMAIL`, `TSUNE_STARTED_FROM` | The person who started the job: their `login` on the repository's forge, the forge's no-reply `email` for the account, and `from`, how they started it. Absent when no person did, when they have no linked account there, and for an eval job |
| `warm` | | Asks the runner to start the run from a [warm workspace](#warm-workspaces) |
| `prices` | `TSUNE_PRICES` | The factory's [price table](budgets.md#prices), as JSON: each model's `input`, `cached_input` and `output` price, in US dollars per million tokens. `tsune agent` uses it to price an agent whose harness reports no cost |
| `budget` | `TSUNE_BUDGET` | What is left of the job's [budget](budgets.md), in `tokens`, `usd` or both. Absent when nothing caps the job. See [Budgets in a run](#budgets-in-a-run) |
| `pipeline_steps` | | The steps, as [Steps](#steps) says |
| `read` | | The other repositories that the run can read, as [Repositories to read](#repositories-to-read) says |
| `unreadable` | `TSUNE_UNREADABLE_REPOS` | The projects left out of `read`, because whoever the job acts for cannot read them, or the control plane got no token for them |
| `siblings` | `TSUNE_SIBLINGS` | The work's other linked jobs, as [Siblings](#siblings) says |

#### Fixing a failed check

After each step of a run with `failed_check`, the runner reads `$TSUNE_DIR/check-cause.json`. A
valid cause other than `regression` ends the run there. The later steps are `skipped`, the report
is `no_change`, and the cause is in `check_cause`. The runner names a file that is not valid once
in the run's log, and the run goes on.

#### Part of an issue

`part_of` is the issue of the job that planned a [linked job](linked-jobs.md#linked-jobs-from-a-file),
or a planning job's own issue. A job with `part_of` has no `issue`. `part_of` is absent when the
job's repository is public and the planning job's repository is not.

#### Budgets in a run

A step's `budget` caps that step in this run. The runner gives each step the smaller of the two
caps, less what the run spent before the step, as JSON in `TSUNE_BUDGET`. It adds up each step's
usage when the step ends. It fails the run at the first step past either cap, with `over_budget`
in its completion.

#### Steps

A step in `pipeline_steps` has `run`, `gate` or `trigger`. A `trigger` names one of these:

- a `pipeline` with its `vars`
- a file in `from`, the `pipelines` that an entry of that file can ask for, and `max`, the most
  entries that the file can hold. The first of `pipelines` is the one that an entry gets when it
  names none.

The runner runs nothing for a trigger step. It reports what the step asks for in the completion's
`triggers`.

#### Repositories to read

`read` lists the other repositories that the run can read:

- the project's [home repository](home-repository.md)
- for a job whose repository is a home repository, the
  [projects](home-repository.md#the-projects-of-a-home-repository) that name it
- for a [linked job of work planned in a home repository](home-repository.md#the-other-linked-jobs-of-the-same-work),
  the home's other projects too

| Field | Type | Meaning |
| --- | --- | --- |
| `repository` | string | Its name, as in `repository` |
| `commit` | string | The full SHA of the commit to read. The home repository always has one. A project has none, and a step clones the tip of its default branch |
| `home` | bool | It is the project's home repository. Steps get it as `TSUNE_HOME_REPO`, `TSUNE_HOME_REPO_DIR` and `TSUNE_HOME_REPO_SHA`. The runner lists every other entry in `TSUNE_READ_REPOS`, with a space between the names |
| `forge_kind`, `forge_api_url` | string | Its forge, which can be another forge than the job's |
| `token` | string | A token to read it with. Without one, the runner uses its own `GH_TOKEN`. The projects of one owner come with the same token |

The runner gives each `token` to git for that repository alone. It keeps the token out of every
file and out of the run's output, as it does `forge_token`.

#### Siblings

`siblings` lists the work's other linked jobs, for a linked job of work planned in a home
repository. It lists only jobs in repositories that the run can read: its own, or one in `read`.

| Field | Type | Meaning |
| --- | --- | --- |
| `job_id` | string | The job's ID, `j_` and 16 hex digits |
| `repository` | string | Its repository |
| `title` | string | Its title |
| `state` | string | Its state, such as `running`, `waiting` or `done` |
| `pull_request`, `pull_request_state` | number, string | Its pull request, and whether it is `open`, `merged` or `closed`. Absent before it has one |
| `branch` | string | `tsune/` and its ID while its pull request is open, absent otherwise |

The runner refuses a run with a sibling whose `job_id` has another form, whose `branch` is not
its own, or whose `repository` is no repository. It gives `siblings` to every step as JSON in
`TSUNE_SIBLINGS`, which is empty for a run with none. It protects each clone of a sibling's
branch at `$TSUNE_DIR/branches/<repository>/<branch>`, as it does the clones of `read`.

### Ack

| Field | Type | Meaning |
| --- | --- | --- |
| `run_id` | string | The run that the answered message was for |
| `of` | string | `events` or `completion` |
| `cursor` | int | For `events`, the sequence of the last event that the control plane stored for the run |
| `error` | string | Empty when the control plane recorded the message |
| `retry` | bool | When `error` is set, sending the same message again may succeed |

## The stream

A stream goes through these steps:

1. The runner opens `Connect` and sends `hello`.
2. The control plane records the runner on the fleet page and answers `welcome`. A runner that
   gets no `welcome` within 10 seconds treats the stream as failed.
3. The runner sends one `ready` for each free slot.
4. The control plane answers each `ready` with at most one `run`. It sends the `run` as soon as a
   run that the runner can take is queued. A runner never polls.
5. While a run executes, the runner sends `heartbeat` for it every 30 seconds and `events` about
   once a second. Only one `events` message per run is unanswered at a time.
6. When the run ends, the runner sends its last `events`, then `completion`. It sends `ready`
   again when the slot is free.

While the stream is open, the control plane records the runner again every 5 seconds, so the
runner stays online. A `ready` lasts only as long as its stream. After a reconnect, the runner
sends `ready` again for each free slot.

Each message is independent of the others on the stream. The control plane may answer messages
for different runs out of order. It answers at most 16 `heartbeat`, `events` and `completion`
messages of a stream at once. It reads no more from the stream until it answers one.

### Leases and cancellation

Each run has a 10-minute lease, and a `heartbeat` renews it. When a lease expires, the control
plane treats the runner as lost, and the job's retry policy decides what happens next.

A runner that starts again after a crash may know the runs that it lost. It can report each at
once, before its first `ready`: the `events` that it did not send, then a `completion` whose
`state` is `cancelled`.

When nobody cancelled the run, the control plane treats that as a lost
runner too, so the job does not wait for the lease. Before the report, the runner stops whatever
the run left running. The job's next run can start as soon as the control plane has the report. Tsune's local runner does this. The lease is the fallback for a runner that cannot
report, or does not come back.

The control plane sends `cancel` when someone cancels the run, or when the run is not active or
not this runner's. On the stream, the control plane sends `cancel` as soon as the run's job
changes. It also answers a `heartbeat` for such a run with `cancel`. A runner that gets `cancel`
stops the run, then still sends `events` and `completion`.

### Acknowledgements

- After an `ack` of `events`, the runner sends only events with a sequence above `cursor`.
- After an `ack` of `completion` with no `error`, the run is over. The runner deletes its files.
- After an `ack` with `retry` true, the runner sends the same message again, with backoff.
  `events` sent again start at the same sequence, and may carry events written since.
- After an `ack` with `retry` false, sending the message again cannot help. The runner logs the
  error and stops sending it.
- When the stream or the `Exchange` breaks before an `ack` arrives, the runner sends the message again. The
  control plane records each event once, by its sequence. A second `completion` for a run that already ended
  gets an `ack` with the `error` `run is not active` and `retry` false. After a try with no answer, that
  `error` has two possible reasons, and the runner cannot tell them apart. Either the control plane took the
  result at such a try, or it ended the run before and the result is lost.

## The fallback

A runner uses `Exchange` when `Connect` fails and `Exchange` succeeds. That happens behind a proxy
that speaks only HTTP/1.1. The runner logs one line when it falls back. It does not fall back when
`Connect` gets a redirect.

| `ExchangeRequest` field | Type | Meaning |
| --- | --- | --- |
| `hello` | `Hello` | The runner's `Hello`, in every request |
| `messages` | `RunnerMessage` array | The messages to send, never `hello` |
| `wait_millis` | int | How long the control plane may hold the call open for a run. The control plane caps it at 25,000 |

The control plane handles the messages in order. `ExchangeResponse.messages` holds its answers:

- a `run` for each `ready` that it could fill
- a `cancel` for each `heartbeat` whose run stops
- an `ack` for each `events` and `completion`

The control plane holds the call for up to `wait_millis` when three things are true. The request
has a `ready`, no run is queued for the runner, and nothing else needs an answer. It answers as
soon as a run is queued, or with no messages when the time is up. This is a long poll.

The runner sends one waiting `Exchange` with one `ready` for each free slot. It sends `heartbeat`,
`events` and `completion` in their own `Exchange` with no wait. In the fallback, `cancel` arrives
only in the answer to a `heartbeat`.

## Reconnecting

A `ready` can fail in three ways. The stream may not open, it may break while the `ready` waits
on it, or the `Exchange` that carries the `ready` may fail. The runner then waits before it tries
to reach the control plane again.

Each wait is a random time between half a step and the whole step. The first step is 2 seconds,
and each failed try doubles it, up to a minute. The random part spreads out runners that lost the
control plane at the same moment, such as when it restarted.

A runner's slots share the wait, so the runner makes one try per step, not one per slot. A try
opens a stream, or in the fallback sends an `Exchange` with no messages and no wait. The first
answer, a `welcome` or an `ExchangeResponse`, ends the wait. Each free slot then sends `ready`
again, and the next failure starts again at the first step.

A runner whose token the control plane refuses waits the same way. So does a runner whose address gets
421. If no stream opened since the runner started, the log of the Go SDK gives the reason that the
control plane sent.

The wait holds back only `ready`. The runner sends `heartbeat` on its own schedule. It sends
`events` and `completion` again as [Acknowledgements](#acknowledgements) says, so one of them may
open the next stream first.

## Token refresh

Before each step, a local runner calls `RefreshToken` with `{"run_id"}` and gets
`{"token", "agent", "read"}`.

- `agent` is a new `agent_token`. It is absent when the run has none.
- `read` holds a new token for each repository in the run's `read`, by its name. The run keeps
  the token that it has for a repository that is left out. An example is a project that whoever
  the job acts for can no longer read. The run ignores a token for a repository that is not in its `read`.

The runner calls it for every run, with or without a `forge_token`. The control plane first asks
the forge whether whoever the job acts for can still write to the repository and read the home
repository.

| Case | Code |
| --- | --- |
| The control plane has no GitHub App | `not_found` |
| The run does not exist | `not_found` |
| The run is another runner's | `permission_denied` |
| Whoever the job acts for can no longer write to the repository, or read the home repository. The run already ended | `permission_denied` |
| The run is not `running` | `failed_precondition` |
| The forge did not answer | `unavailable` |

`not_found` lets the step start with the credentials that the run has. After
`permission_denied`, `failed_precondition` or `unauthenticated`, the step does not start, and the
run fails. After any other error, the runner asks again for two minutes, and then the step does
not start either. A runner that does not ask learns of a refusal from the `cancel` that answers
its next `heartbeat`.

## Warm workspaces

A project can declare a setup, such as `npm ci && go mod download`, in `.tsune/setup.yaml`. A
runner whose hello says `warm_workspaces` runs the setup once and keeps what it leaves. That is
the project's warm workspace. Later runs of the project then start with the clone and what the
setup installed in place. The control plane sets a run's `warm` only for such a runner.

| `warm` field | Type | Meaning |
| --- | --- | --- |
| `key` | string | The hex SHA-256 that names the warm workspace, read from the setup file and the files that it lists as its key. A new key builds a new one. |
| `commit` | string | The tip of the default branch that the key was read at |
| `run` | string | The setup, a shell script |

A run with `warm` starts from a copy of the warm workspace for `key`: the workspace and the home
that its setup left. A runner that keeps none for `key` builds one first. It clones `repository`
at `commit` when the run names a repository, and runs `run` in the workspace, in the run's own
isolation.

The setup runs with none of the run's secrets: no forge token and none of the variables the
runner passes to steps. A run's changes never reach the warm workspace. A setup that fails leaves
the run to start empty and report `cold`, never to fail. A warm workspace that the runner will
not keep or cannot copy, such as one that holds a secret of the run, does too.

A completion's `warm` says how the run started:

| `warm` | The run started |
| --- | --- |
| `built` | From a warm workspace built for it |
| `hit` | From a warm workspace that the runner kept |
| `cold` | Empty |

It is `hit`, `built` or `cold` for a run whose request had `warm`, and empty for one without.

## Conformance

[`api/runner/conformance`](../api/runner/conformance) checks a runner against this page. For each
case, `conformance.Run` serves a fresh control plane. It calls a function that you give it to
start your runner against that control plane. It fails the case where what your runner sends
breaks a rule here, and each check quotes the sentence that it holds the runner to. The cases run
side by side, so several of your runners run at once. The local, Docker and Kubernetes runners pass
it, and so does the example runner.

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

Give your runner a short heartbeat interval for the test, and give the suite the same one. With
the spec's 30 seconds the suite takes minutes, and with 300 ms it takes about ten seconds.

| Option | What it does |
| --- | --- |
| `conformance.Options.HeartbeatInterval` | How often your runner renews a lease. Zero means the spec's 30 seconds |
| `conformance.Options.TriggerSteps` | Says that your runner runs trigger steps and gives each step `TSUNE_DIR`. The cases of trigger steps run only when it is set |
| `conformance.Options.SecretVariable` | A variable that your runner passes to every step. The suite checks that a setup does not get it |

The runs that the suite sends have shell steps such as `true`, `exit 3` and `sleep 120`. The cases
of warm workspaces run only for a runner whose hello says `warm_workspaces`, and they send setups
without a repository.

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
	http://127.0.0.1:7331/api/tsune.runner.v2.RunnerProtocol/Exchange
```
