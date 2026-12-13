# Architecture

Jidoka has one Go control plane with an embedded React UI written in TypeScript, and any number of runners. The UI talks
to the control plane through a TypeScript client generated from the public API contract in
`api/jidoka/v1` ([ADR 0003](docs/adr/0003-api-contract.md)); runners dial out with the runner
protocol in `api/runner/v1`.

## Words we use

[GLOSSARY.md](GLOSSARY.md) defines every term. The ones this page relies on:

- **Job:** one piece of work with one pipeline and one branch (`jidoka/<job id>`).
- **Run:** one attempt to execute a job on a runner, from the first step to the last or to a
  gate. A job can have more than one run when it is retried, rerun, replied to, or resumed.
- **Step:** one entry in a pipeline (a shell command, an agent, a gate or a trigger), run in
  order during a run.
- **Runner:** a daemon that asks the control plane for runs and executes their steps.
- **Forge:** a code host, such as GitHub. The control plane reaches every pull request, check,
  merge, review, comment, label, issue, step token and web link through the `forge.Forge`
  interface (`internal/forge`). A repository is named by a `RepoRef` (host, owner, name),
  stored as `owner/name` on github.com and `host/owner/name` elsewhere, and `forge.Forges`
  finds the forge for its host. Inside a run, steps reach the job's forge through `jidoka`
  commands (`checkout`, `push`, `pr open`, `merge`), which use `forge.Step`, the per-pull-request
  part of a forge, with the step's own token. The adapters are GitHub (`internal/forge/github`,
  through `gh`) and Forgejo (`internal/forge/forgejo`, its REST API); `forges:` in `config.yaml`
  names each Forgejo, and a run tells its runner the forge's kind and API root.

## Control plane and UI

The control plane stores jobs, runs, automations, users, tokens, and pipelines in SQLite or
PostgreSQL (`DATABASE_URL`). It never runs a step. Runners dial out to the control plane, so a
runner behind a firewall needs no inbound route. When several control-plane processes share one
database, a `leader_leases` table ensures only one of them runs the job workflows and the
background loops, during rolling deploys too (see [Orchestration](#orchestration)).
Both engines take their schema from one migration history in `internal/database/migrations/`
([ADR 0004](docs/adr/0004-schema-migrations.md)).

The UI has six top-level sections:

- **Home:** what waits on the person signed in (every job paused at a gate they may decide,
  every pull request held for a person to merge, then every job they started that failed in the
  last week), what is on the line, what shipped today, and a composer that starts a job. A held
  pull request the merge gate judged has **Merge**, as on the job page. The nav count and the
  command palette read the same inbox.
- **Insights:** jobs finished, success rate, merges without a person and spend over 7, 30 or 90
  days, each against the days before; the runs of each day; and each harness and model. All from
  `InsightsService/GetStats`.
- **Jobs:** a 4-column board (**Queued**, **Running**, **Review**, **Done**) and a paginated
  list. Auto-merging pull requests waiting on CI stay in **Running** as `Waiting for CI`; jobs
  paused at an approval gate (`waiting`, with a `Gate` badge) and pull requests waiting for a
  person (`Needs you`) appear in **Review**. Board cards display each job's pipeline badge.
- **Automations:** saved and scheduled jobs from the database or `factory/automations/`, with
  optional cron schedules, pipeline `vars`, `runs_on`, and harness or model overrides.
- **Runners:** online runners, their labels and harnesses, busy slots, and queue wait times.
- **Settings:** setup checks, projects, GitHub App, Linear, tokens, team and invites (3-role
  RBAC: `admin`, `member`, `viewer`, with optional GitHub OAuth), each member's forge accounts
  (GitHub's from signing in, the others linked by an admin), pipelines and agents, and
  account. A new install opens on Settings overview until every required check passes.

A project is a repository Jidoka works on: listed in `github.repositories` or added in
Settings (stored in the `projects` table, active with no restart). Edits to `config.yaml` or
`factory/` apply live via `jidoka reload` (`jidoka.v1.PipelineService/Reload`).

A job page reads as runs, then steps, then what the picked step did: every run, newest first,
with its steps and each step's state (including `waiting` on a gate and `Held` on `merge` when
waiting for a person), and beside them the picked step's live log, an agent step's transcript
(its log read as messages and tool calls), and the change its run kept.
A decision comes first: a **Gate** panel with the gate's message, safe `<pre>` details, and
**Approve** / **Deny** controls (for `admin`/`member` roles), or a pull request the merge gate
held for a person. Its **Merge** opens a dialog that shows why the pull request waits
(`GetJob`'s `hold`, what Jidoka said when it left it open) and the merge gate's verdict before
it sends `JobService/MergePullRequest`. The control plane merges with Jidoka's token, at the head
the job's merge gate run judged, and refuses when commits were pushed since, when the forge
refuses (a required review, a protected branch) or for an eval job. The person goes in the audit
log (`job.merged`), in the job's history and event log (`pr.merged`), and in a comment on the pull
request. The job ends only when its workflow sees the merge, as after a merge on the forge, so
reviews, `on_merge:` triggers and lessons work as they do then. Parent and direct child job links
sit under the runs. **Run again** adds an
entry to the job and queues a new run on the same branch (and a failed run with a saved
checkpoint can rerun from a picked step; when the checkpoint cannot be saved, for example
because it exceeds `4 MiB`, the failed step's error says so). **Reply**, under the step's log,
adds a note to the job's log for its next run (`JobService/ReplyJob`). It never stops a run: a
job with no run going runs again at once, and one whose run is queued, running or at a gate
keeps the note for its next run, so a run that ends meanwhile runs the job again instead of
ending it. A run that started from a reply shows it in the runs column. **Start one like this** opens the
**New job** form filled from the job. The form renders fields for any declared pipeline inputs
and sends `JobService/CreateJob`. Jobs start from the web app, [run API](docs/run-api.md),
[MCP](docs/mcp.md) (`POST /mcp`), automations, linked triggers (`trigger:` / `on_merge:`), or
[Linear](docs/linear.md).

```mermaid
flowchart LR
    Assign[Web app, Run API, MCP] --> Intake
    Schedule[Automations & Linear] --> Intake
    Intake --> Store[(SQLite or PostgreSQL)]
    Store --> Engine[Job engine & PR Steward]
    Engine --> Queue[Run queue]
    Local[Local runner] -->|runner protocol stream| Queue
    Docker[Docker / gVisor runner] -->|runner protocol stream| Queue
    Kube[Kubernetes runner] -->|runner protocol stream| Queue
    E2B[E2B runner] -->|runner protocol stream| Queue
    Local --> Steps[Pipeline steps in an empty workspace]
    Docker --> Container[Hardened container / runsc per run]
    Kube --> Job[gVisor Job per run]
    E2B --> MicroVM[E2B microVM per run]
    Steps --> GitHub[GitHub: branch, PR, comments]
    Container --> GitHub
    Job --> GitHub
    MicroVM --> GitHub
```

## Jobs and runs

A job has one pipeline, resolved pipeline `vars` (exposed as `JIDOKA_INPUT_<NAME>`), and one fixed
branch, `jidoka/<job id>`. A fresh run starts at the first step in an empty workspace. Steps
run headless without mid-step Q&A; when an agent guesses, it writes each guess to `assumptions.md`,
and the publish step puts them in the pull request. The implement agent follows a playbook from
the router skill and says which in `route.json`, and `jidoka pr open` ends the pull request's
body with that route, except for an eval job, whose pull request stays blind to the factory that
made it. The runner also reads it when the run's steps end and reports it with the
run, which keeps it (`runs.route`), so the job page shows it beside the run's agent steps.

Between runs, Jidoka keeps what a step pushed to Git, the job log, and (when a run fails
after `checkout` or pauses at a `gate:` step) a **workspace checkpoint** in `run_checkpoints`
(`BaseSHA`, commits beyond `BaseSHA`, uncommitted worktree diff, and `$JIDOKA_DIR` control
files).

**Human approval gates (`gate:` steps):** When a runner reaches a `gate:` step, it reads any
configured `details` file (up to `64 KiB`), captures a checkpoint (failing closed if over `4 MiB`
or if git snapshotting fails), reports `RunWaiting` to the control plane, frees its runner slot,
and deletes the workspace. The control plane stores the checkpoint and gate metadata, subtracts
elapsed execution time from the job's running-time timeout budget (`remaining_timeout_ms`), and
moves the job to `waiting` (or fails it immediately if the job came from an automation and the
gate has no `timeout:`). Approving (via web UI, Run API, or MCP with `run` scope) atomically
moves the job back to `working` with `resume_from_step` set to the step after the gate and
queues a run on any online runner matching `runs_on` and harnesses; that runner checks out the
repo, restores the checkpoint against the pinned `BaseSHA`, and continues. Denying, cancelling,
or passing `gate_timeout_at`, which the job's workflow waits for, transitions `waiting` to
`cancelled`. The
remaining running-time budget stays in the store either way.

**Linked job triggers (`trigger:` steps and `on_merge:`):** A `trigger:` step runs inside the
runner without calling back to the control plane (preserving sandbox isolation on Docker and
Kubernetes runners). The runner attaches triggered pipelines to its run completion report (whether
the run finishes or pauses at a gate), and the control plane creates each child job idempotently
via `sources.Intake` (`source: trigger`, `parent_job_id`, and `JIDOKA_PARENT_JOB_ID`).
Top-level `on_merge:` rules fire once idempotently in the control plane whenever a non-cancelled
parent job's pull request merges (via auto-merge, human merge, or already-merged at run
completion), passing the landed merge commit SHA as `JIDOKA_MERGE_SHA`. Load-time validation
checks target pipelines, required inputs, and cycles across the combined `trigger` + `on_merge`
graph after `extends` expansion.

The runner turns the steps' outcome into one report. If any step fails, the run fails. If a gate
is reached, the job enters `waiting`. Otherwise the report is `no_change`, with `result.md` as
its summary. After a completed run, the control plane checks the branch for a pull request: an
open pull request puts the job in `pr_ready`, and a merged one puts it in `done` (and fires any
`on_merge` triggers).

**Merge gate run ([ADR 0019](docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)):** A
pipeline that merges names where its merge gate run starts with `merge_gate_run: <step>`, and the
default pipeline names `merge-gate`. Every other run of the job carries out the steps before that
step. When such a run ends with an open pull request, the job stays `working`, records the head
the forge reports as `merge_gate_head`, and queues the merge gate run: the `checkout` step, then
the steps from `<step>` on, in a fresh workspace and control directory on any runner. Its
request carries the head as `head_sha`, which steps get as `JIDOKA_HEAD_SHA`, and the shipped
`checkout.sh` switches the job's branch to it. The run restores no checkpoint and saves none,
and the job's harness and model overrides do not apply to it. The job reaches `pr_ready` when
it ends. A reply that arrives meanwhile is not read by it, so the job then runs from its first
step again.

`github.auto_merge` reaches every step as `JIDOKA_AUTO_MERGE`. The default pipeline's merge gate
run is `merge-gate` and `jidoka merge --without-review --require-gate` (`internal/ship`). That
step posts the merge gate's verdict on the pull request, saves its `decision`, `risk`, and
`reason` on the job, hands the pull request to the control plane, and ends right away so the
runner does not wait on CI. The step names the head commit it judged, and holds the pull request
when the forge's head is another commit.

The runner opens a private pipe for the hand-off only when a step's whole command is
`jidoka merge`, so no other step, and nothing an earlier step left running, can hand a pull
request over. `jidoka` reaches steps through `$JIDOKA_DIR/bin`, first on `PATH`, so a script
named `jidoka` cannot stand in for it, and the local sandbox keeps `bin/`, `agents/`,
`prompts/`, `scripts/` and `skills/` read-only to steps. A container runner reports its own result,
though, so the control plane still trusts only the factory for how a pipeline merges. It reads `--without-review`, `--require-gate` and observe mode
(`JIDOKA_AUTO_MERGE=false`) from the pipeline's own step whose `run:` is exactly `jidoka merge`,
takes a hand-off only from a merge gate run of a pipeline with one, holds a hand-off that names
no head commit, and holds one whose head is not the head the merge gate run was given.

Every minute, each job's workflow checks the job's pull request. It merges only when
`github.auto_merge` is `true`, `merge-gate.json` approved it as `low` risk (plus `review.json`
`accepted` in pipelines that run a review step without `--without-review`), and all checks pass.
Just before it merges, it reads the pull request's diff from the forge (`forge.Forge.PullDiff`)
and runs the tripwire on it, because the step's own tripwire ran in a workspace the job's agents
could change. A hit, or a diff the forge cannot send whole, leaves the pull request open. The
merge names the head it checked, so a later push never merges. If a check fails or a parallel merge causes a conflict
(`DIRTY` or a conflicting branch update), **PR Steward** queues a fix run on the same branch as
often as the pipeline's `retry.checks_failed` says, or `github.steward_retries` times (default `2`)
when it does not, without overwriting human commits or inflating human rerun counts. Once steward
retries run out (or when there are none), a failed check fails the job and a conflict stays open
for a person. A missing or invalid `review.json` or
`merge-gate.json` leaves the pull request open. When `notify.webhook` is set, the engine sends
a Slack-compatible JSON post (with a link from `server.public_url` and, for gates, the static
`gate.message` — never `gate.details`, prompts, or agent output) when a job pauses at a gate,
needs a person, or fails. See [Factory files](docs/factory.md#pipelines).

A repository can keep **formal checks** in `.jidoka/verify/<name>/SKILL.md`, each naming the code
it covers and the commit at which it last described that code. The shipped `formal-verify`
pipeline runs `jidoka verify` in its merge gate run, just before `jidoka merge`. It reads the
checks from the base branch, runs each one whose covered code the change touches, and writes
`verify.json` with `pass`, `fail` or `drift` for each. `jidoka merge` holds the pull request
unless every check passed at its head, and the tripwire sends any change under `.jidoka/verify/`
to a person. See [Formal checks](docs/factory.md#formal-checks).

| State | Meaning |
| --- | --- |
| `working` | A run is queued or running |
| `waiting` | Paused at a human approval gate with a saved checkpoint; runner slot is free until approved, denied, cancelled, or timed out |
| `pr_ready` | A pull request is open and no run is active |
| `done` | Finished with no open pull request |
| `failed` | A step failed after its retries, a gate checkpoint could not be saved, an automation hit a gate without a timeout, the pipeline is gone, no runner took its run within the queue timeout, or the runner was lost once more than its retries allow |
| `cancelled` | Someone cancelled or denied the job, or a gate timed out. Its pull request stays open |

A job retries after a lost runner, a failed or timed-out run, and a pull request whose checks
failed, as often and after as long a backoff as its pipeline's `retry:` block says
([Retries](docs/factory.md#retries)). By default a lost runner is retried twice, so a job runs
three times in all, and a failed run never. `jobs.Decide` counts the retries and sets when the
next run may start (`Job.RetryAt`), and the job's workflow queues no run before then.

Each run has a deadline from the pipeline's `timeout` or `server.run_timeout`, which counts only
the time it runs. A run may wait for a runner as long as the pipeline's `queue_timeout` or
`server.queue_timeout` says, and without limit when neither does. The run keeps the time it must
be taken by (`runs.queue_timeout_at`), and the job's workflow waits for it. A run still queued
then is cancelled and its job fails, in the transaction that holds the job's row as a claim
does, so a run claimed a moment before stays claimed. The error names what no online runner
had, from the same check a claim makes (`engine.Wait`), or that its project was at its cap.

A project may cap how many of its jobs run at once, with `max_running_jobs` under `projects:`
in `config.yaml`, or in Settings for a project added there. The cap counts jobs, not runs. A
job takes one of its project's places when a runner claims its run (`Job.HoldsPlace`, which
`jobs.Decide` sets on `run started`) and keeps it until it stops working or waiting at a gate,
so its retries, its resume after a gate and its merge gate run are never held back. A claim
gives a runner a queued run of a job that holds no place only while its project has a free
one, and counts the places under a lock on the project (an advisory lock on PostgreSQL; SQLite
has one writer), so two claims at once never both take the last place. A run held back stays
queued, and the job page, its preview and Home say it waits for its project's cap. When a job
stops, its change wakes the waiting runners, and the next claim takes the run. A step that
prints nothing for its `idle_timeout` (15 minutes by default) is stopped so a hung agent frees
its slot. Jidoka records tokens and cost reported by agents, but does not enforce a spend cap.
Use your model provider's spend limits.

A job's lifecycle is one pure function, `jobs.Decide`. It takes a job and an event and
returns the job that results, with its effects, such as the event to append to the job's event log,
messages, log entries, checkpoints to drop and linked jobs to start. `Decide` does no I/O. Storage loads the job, calls
`Decide` and records the result. `runs.Decide` does the same for a run. The table lists the
common moves:

| From | Event | To |
| --- | --- | --- |
| working | run ended: pull request ready and open | pr_ready |
| working (replied) | run ended: pull request ready and open | working |
| working (replied) | run ended: no change | working |
| working (replied) | run ended: step failed | working |
| working (replied, merge gate run next) | run ended: pull request ready and open | working |
| working | run ended: pull request for the merge gate run | working |
| working | run ended: pull request ready but none open | failed |
| working | run ended: no change | done |
| working | run ended: no change, pull request left open | pr_ready |
| working | run ended: no change, pull request merged | done |
| working | run ended: waiting at a gate with a timeout | waiting |
| working | run ended: waiting at a gate without a timeout | waiting |
| working (automation) | run ended: waiting at a gate without a timeout | failed |
| working | run ended: step failed | working |
| working | run ended: timed out | working |
| working (retries used up) | run ended: step failed | failed |
| working (retries used up) | run ended: timed out | failed |
| working | run ended: no report | failed |
| working | run ended: refused | failed |
| working | run ended: runner lost | working |
| working (retries used up) | run ended: runner lost | failed |
| working (retries used up) | reply | working |
| waiting | reply | waiting |
| working | cannot run | failed |
| working | queue timed out | failed |
| working | cancel | cancelled |
| waiting | gate approved | working |
| waiting | gate denied | cancelled |
| waiting | gate timed out | cancelled |
| waiting | cancel | cancelled |
| pr_ready | reply | working |
| pr_ready | checks seen merged | done |
| pr_ready | checks seen failed | failed |
| pr_ready | steward requeue | working |
| pr_ready | merged by a person | pr_ready |
| pr_ready | pull request seen merged | done |
| pr_ready | pull request seen closed | done |
| pr_ready | run again | working |
| pr_ready | cancel | cancelled |
| failed | pull request seen merged | done |
| failed | run again | working |
| failed | reply | working |
| done | run again | working |
| done | reply | working |
| cancelled | run again | working |

The control plane refuses a run that a runner has claimed when the run's pipeline is gone,
its run timeout is used up, its repository or token cannot be reached, or its checkpoint
cannot be loaded. A job fails with `cannot run` before a run is queued, when its pipeline
is gone. The golden table in
[`internal/jobs/testdata/decide.golden`](internal/jobs/testdata/decide.golden) lists every
state against every event, including the moves a job cannot make. A test checks each row
of the table above against it.

### Orchestration

Every module starts, signals and cancels a job through the `Orchestrator` port
(`internal/orchestrator`). Its one adapter, `engine.Durable`, runs each job as a
[DBOS Transact](docs/adr/0013-durable-execution-with-dbos.md) workflow, on SQLite and on
PostgreSQL alike, so a gate's deadline, a retry's backoff, a queued run's queue timeout and the
wait for checks survive a crash of the control plane. A workflow holds no job state and changes a
job only through the jobs store and `jobs.Decide`. Its one step, `Engine.Advance`, reads the job,
does once what the job awaits (queue a run, time out a queued run or a gate, look at the pull
request) and says how long to wait, which for a job that waits to retry is until its backoff has
passed, and for a job whose run waits for a runner until its queue timeout; the workflow then
waits for a wake or for that time. A store command wakes the job's workflow after it commits, and so do a run's
end and a lost lease. DBOS keeps its tables in Jidoka's database: the SQLite file, or the `dbos`
schema on PostgreSQL.

`leader_leases` holds one lease, `control-plane`, for 45 s, renewed every 15 s. Only its holder
runs:

- the job workflows, as one fixed DBOS executor, so a new leader recovers the last one's
  (open-source DBOS recovers only its own executor's workflows);
- a supervisor that, at launch and every minute, gives each live job without a workflow one,
  which covers a crash between a command and its wake;
- the sweep that ends, every second, each run whose 10-minute lease ran out as a lost run. It
  stays a sweep because a run can outlive its job's workflow: a job cancelled while its runner
  is gone has no workflow, yet its run holds a runner slot until the lease runs out;
- the outbox worker ([ADR 0010](docs/adr/0010-transactional-outbox.md));
- the automation schedules, the Linear, GitHub Issues and Forgejo pollers, and the pruning of
  sign-ins and retained data.

Every other process serves the API and wakes workflows through a DBOS client it never launches.

`jidoka start --role` runs one part of the control plane in a process
([ADR 0016](docs/adr/0016-control-plane-roles.md)). `all`, the default, runs every part. `api`
serves the API, the streams, MCP, the runner protocol and the web app. `scheduler` runs the
leader's work above once it holds the lease. `fanout` serves only `WatchJobs` and `WatchJob`.
Every role serves `/healthz`. A role other than `all` needs PostgreSQL. On PostgreSQL, each
process sends what its stores commit on a `LISTEN`/`NOTIFY` channel (`database.Channel`), and
hears there what the other processes commit, so a stream or the outbox worker on one process
wakes for a commit on another.


## Intake

Work comes from the web app (**New job** and **Automations**), the [run API](docs/run-api.md)
(`JobService/CreateJob`), [MCP](docs/mcp.md) (`POST /mcp`, using bearer tokens with `read` or
`run` scope), automation schedules, linked child triggers (`trigger:` steps and `on_merge:`),
[Linear](docs/linear.md), and evals. Each job records its source (`web`, `api`, `mcp`, `schedule`,
`trigger`, `linear` or `eval`) and a link to the original issue or parent job when there is one; see
[job sources](docs/designs/issue-sources.md).

**Evals** (`jidoka eval`, `EvalService`) replay past jobs with a candidate factory. The runner
measures every run's change when it ends: the commit the branch started from (the merge base of
`HEAD` and the base branch, or the job's own base commit) and the files, lines added and lines
deleted since, stored on the run. `engine.Candidate` makes the candidate a factory snapshot with
auto-merge off, and `sources.Intake.StartEval` checks every job, or picks the newest finished
jobs of the pipelines `factory.Touched` says the candidate changes, and creates one eval job for
each trial of each job (`--trials`, 1 to 5), with the original's prompt, pipeline, inputs, overrides
and merge commit, a `replay_of` link to it and its trial number, its first measured base commit,
and the snapshot, which the job keeps for every run and a prune keeps while the job exists. The
engine queues an eval job's runs with that snapshot, with no warm workspace, and sends the base
commit as `JIDOKA_BASE_SHA`. `jidoka checkout` ends the run's clone at that commit, with no later
ref, reflog entry or object, and the runner runs its `agent:` steps without the forge token, so the
agent cannot find the change the original made in Git (what stays open is in
[the configuration docs](docs/configuration.md#trying-a-factory-change-on-past-jobs)). `jobs.Decide` drops the effects of an eval job that reach outside Jidoka
(linked jobs, webhook notices, tracker updates) and never lets one wait on its checks, so the
engine never merges its pull request. Once the eval job ends, the engine's pull request watcher
closes the pull request and deletes its branch (`forge.Close`). `insights.Eval` compares each job with its replay: state, tokens, cost,
run time, merge gate, held-out tests and change, counting only the runs of each job's first turn,
which the jobs store reads from its log (`FirstTurns`), and adds up each eval job that ended and,
once, each job it replays. An eval job's merge gate run alone gets the number of the replayed
job's merged pull request (`RunRequest.ReplayPR`), and a `jidoka holdout` step there copies the
test files that pull request changed onto the eval job's work, runs them and writes
`holdout.json`, which the runner reports and the runs store keeps (`runs.holdout`) from that run
alone. `insights.CompareEvals` sets evals side by side over the jobs all of them replayed,
trial by trial, and judges each pair by one rule: an eval is better only when its lowest
per-trial rate is above the other's highest. The rate is the share of eval jobs that passed their
held-out tests when both evals ran them for the same jobs, and the share the merge gate would
allow otherwise. See [Trying a factory change on past jobs](docs/configuration.md#trying-a-factory-change-on-past-jobs).

**Lessons passes** propose what people's corrections teach as one pull request on the factory's
repository, which a person merges or closes ([Lessons from corrections](docs/factory.md#lessons-from-corrections)).
A lessons pass is a job of a pipeline with a step whose whole command is `jidoka lessons plan`,
so the control plane still runs no step. Before its run is queued, `engine.collectLessons` settles
the lessons the last pass proposed by what the jobs store recorded of its pull request, then reads
each merged job no pass read (`forge.Forge.ReviewComments`, `PullCommits`, the job's log and runs),
keeps what `lessons.Corrections` counts, and marks the job read in the same transaction of the
lessons store. `Assign` puts the store's evidence and candidates among the run's prompts as
`prompts/lessons-input.json`. The run's agent groups the evidence, `jidoka lessons plan` and
`jidoka lessons pr` run `lessons.Plan` on it, and the pull request's body is Go's, citing every
piece of evidence. When the run ends, `Complete` plans again from the store and the groups the
run reported (`Completion.LessonGroups`) and records the plan. A lesson from one project goes in
its overlay, `factory/projects/<repo>/`; one from two or more is shared. An eval of a lessons
pass records nothing.

A tracker such as Linear implements the `tracker.Tracker` port. `sources.Poller` polls every minute,
starts jobs through the same intake. What a job tells its tracker is not sent from the poller:
`jobs.Decide` returns a `Tell` for each milestone a move reaches (In Progress with a comment, an
approval-gate comment with the static gate message and job link, the pull request link, Done on
merge, a comment on close, the result when there is no pull request, or the failure), the jobs
store writes it as a `tracker` row in the outbox with the event, and the engine delivers it. Linear
comments carry an ID derived from the row's key, so a repeat is refused and counts as sent. GitHub
Issues and Forgejo comments take no key, so a crash between the call and the mark can comment
twice, never more. A tracker that is not configured leaves its rows waiting. A job's rows go in
order. A reply on the issue from an allowed user after a job ends runs that job again with
the reply in its log; replies left while a job is `working` or `waiting` at a gate are deferred
until it ends. Removing Jidoka or moving the issue out of started states cancels a `working`
or `waiting` job, once the tracker was told it started. The read position is stored as a cursor.

Each request has a unique source key, so sending it twice has no effect. Jidoka does not
read GitHub comments. Every minute each `pr_ready` job's workflow checks GitHub for the pull
request on the job's branch. A merge or close moves the job to `done` with `pr_state` and
`pr_state_at` set, fires any `on_merge` triggers on merge (passing `JIDOKA_MERGE_SHA`), and
the job tells its tracker.

Time-to-merge stats come only from stored timestamps (`pr_opened_at`,
`first_review_at`, `human_reviews`, and `human_touches`). Bot reviews are skipped. Each human
reply or **Run again** adds a row to `human_touches`. Running a merged job again clears these
times so its next pull request is measured fresh.

`internal/insights` computes the stats Insights and Home show, the ledger and each job's figures. It owns
no table and runs no SQL. It reads facts about jobs from the jobs store and facts about runs
from the runs store, each answering about its own tables, and joins them in Go by job ID. A
stats request reads only the days it shows.

Only the control plane sends Jidoka's own messages, from `outbox` rows written with the event that
causes them. A crash between sending and marking a row sends it again, so what a target does with
the row's key decides the outcome:

| Kind | Target | After a crash between sending and marking |
| --- | --- | --- |
| `trigger` | the intake, keyed by the child's source key | no duplicate |
| `webhook` | the `notify.webhook` URL, with `Idempotency-Key` | at most one duplicate, unless the receiver honors the key |
| `message` | a comment on a GitHub or Forgejo issue | at most one duplicate, because comments take no key |
| `tracker` | Linear, with the comment ID derived from the key | no duplicate |
| `tracker` | GitHub Issues or Forgejo issues | at most one duplicate, because comments take no key |
| `trace` | the OTLP collector at `telemetry.otlp_endpoint` | the spans are sent again with the same IDs, because OTLP has no idempotency key |

Moving a tracker issue to a state is idempotent, so only its comments can repeat.

## Runners

A runner holds a runner token and talks to the control plane over one Connect stream, the
[runner protocol](docs/runner-protocol.md) ([ADR 0015](docs/adr/0015-runner-protocol-over-one-stream.md)).
Jidoka's runners speak it through the runner SDK, `api/runner/sdk`, and every runner passes the
conformance suite in `api/runner/conformance` ([ADR 0017](docs/adr/0017-runner-sdk-and-conformance-suite.md)).
It sends `ready` for each free slot, and the control plane sends a run as soon as one is queued
for it. Heartbeats, step output and the completion go up the same stream, and a cancel comes down
it as soon as someone cancels the job. The control plane acts only on runs it assigned to that
runner's token. When the network cannot hold a stream, the runner uses `Exchange`, a long poll
with the same messages. `RefreshToken` gives a local runner a fresh GitHub App token before each
step. Operator tokens cannot call the runner protocol. Each run has a 10-minute lease stored in
the database and renewed by heartbeats, so runs outlive control-plane restarts and a lost
runner's job moves to another runner when the lease expires.

Each runner's `hello` reports its kind (`local`, `docker`, `docker (runsc)`, `kubernetes`, or `e2b`), its
slot count, its harnesses and its isolation (`runnerv1.Isolation`, from `none` to `microvm`), which
`config.Runner.Isolation` derives from `runner.yaml`. A run goes only to a runner whose isolation
covers its pipeline's `isolation:`. Runs are queued for the `steps` harness. A local runner checks
`PATH` at startup for `agy`, `claude`, `codex`, and `pi`. A Docker runner probes its image (or
uses `docker.harnesses`). The control plane assigns a run only to a runner that has every
harness the pipeline's agents need (`Factory.Needs`, `engine.HasAll`), and only while the run's
project has a free place under its cap. Agents with a custom
`command` and runs whose pipeline is gone are not matched. A Kubernetes runner leaves harness
choice to its image and takes any run, and an E2B runner leaves it to its template. Settings flags pipelines that no online runner can run.

Step output streams to the control plane about once a second across local, Docker,
Kubernetes, and E2B runners. Inside a step, `jidoka agent` turns the harness stream into readable
lines and writes tokens and cost to `usage.json`. When `claude-agent-acp` is on PATH, a Claude
Code agent runs through it over the Agent Client Protocol instead, with the same lines and usage. The control plane tracks each running run's
current step, start time, and latest action line so the Jobs board can show live progress.

| Runner | Where steps run | Limits |
| --- | --- | --- |
| Local | Processes with a private home and allowlisted env, optionally sandboxed. On macOS the sandbox is Seatbelt (`local (seatbelt)`), which lists what it denied a failed step in that step's log. On Linux it is bubblewrap (`local (bubblewrap)`), where a step sees only the paths it may read or write. Both let a step reach hosts over IP. Seatbelt lets it reach no Unix socket outside its run and its `sandbox.write` paths, so a local tmux, ssh agent or gpg agent stays out of reach. Bubblewrap hides every socket outside the paths a step can see. The git the runner itself runs on a sandboxed workspace, to save or restore a checkpoint, runs inside the same sandbox and never looks inside submodules | OS user, the sandbox when enabled, and GitHub login |
| Docker | Ephemeral hardened container (`--cap-drop=ALL`, `no-new-privileges`, CPU/memory/PIDs caps, optional `runtime: runsc` gVisor) | Container sandbox, optional network/proxy, and GitHub login |
| Kubernetes | One gVisor Job per run, through an egress proxy | Job sandbox, proxy allowlist, and GitHub login |
| E2B | One E2B sandbox per run, a Firecracker microVM that E2B hosts. The E2B API key stays with the runner | The microVM, optional `allowed_hosts` (weaker than a proxy: host names match only HTTP and TLS), and GitHub login |

## Credentials and the GitHub login

Steps use `gh` and `git` directly with the bot's token. With a [GitHub App](docs/github-app.md),
the control plane holds the private key and mints a 1-hour token scoped to that run's
repository alone. A local runner fetches a new token before each step; a Kubernetes pod or an E2B
sandbox keeps its first token for the whole run. The control plane uses cached tokens from the same app for
its own GitHub calls. Runs commit as the app's bot account (`<app-slug>[bot]`). Model and
tracker credentials stay on runners, never on the control plane. Branch protection and token
permissions are what limit a step.

## Configuration

Jidoka runs from one directory, normally a git repository. `config.yaml`, `runner.yaml`, and
`factory/` (pipelines, agents, prompts, scripts, skills, project overlays, automations) are
committed there. `.jidoka/` holds the SQLite database, tokens, and workspaces, and git ignores
it. Commands read the config in the current directory unless `--config` names one, and relative
paths resolve from the config file's directory. Secrets come from the environment or secret
files, never from `config.yaml`. Every run carries `agents/`, `prompts/`, `scripts/` and
`skills/` to the runner, with its job's project overlay from `projects/<repo>/` applied:
`Assign` sends `Factory.FilesFor(repo)` from the run's factory snapshot, so the runner sees only
shared paths. An overlay's prompt is added after the shared prompt of the same name, and its
skill replaces the shared skill of the same name
([Project overlays](docs/factory.md#project-overlays)). A step with `agent: <name>` runs
`jidoka agent <name>`, which builds the command for `claude`, `codex`, `pi`, or `agy`, lists the
skills in the agent's system prompt, and formats its stream.

## Packages

The packages are being regrouped into domain modules ([ADR 0001](docs/adr/0001-modular-monolith.md)).
Their imports must follow its dependency rule, which `internal/archtest` checks.

```text
api/jidoka/v1          the public API as protobuf, with its generated Go messages, Connect handlers and MCP tool list (ADR 0003)
api/events/v1          the job event log: one body struct per event type and the stored record, with the versioning rules
api/runner/v1          the runner protocol: every payload between control plane and runners, and the rules both apply, such as what a merge step is
api/runner/sdk         a runner's side of the runner protocol in Go, which Jidoka's runners and the example runner in api/runner/sdk/example run on
api/runner/conformance the suite every runner passes: a scripted control plane that checks what a runner sends against the spec
internal/cli           CLI commands (init, start, reload, eval, runner, token, invite, user, factory, update, agent, ship, checkout, pr, lessons)
internal/config        YAML configuration loading and validation for control plane and runners
internal/jobs          a job's lifecycle as one pure state machine, Decide, with its golden table
internal/jobs/store    owns the jobs table and what hangs off a job (its log, its append-only event log, the outbox of what it sends outside Jidoka, human touches, source cursors), recording what Decide returns; it owns the transactions that change a job and its runs together; its queries are generated by sqlc
internal/runs          a run's lifecycle as one pure state machine
internal/runs/store    owns the runs table and what a run saves (events, progress, stages, patch, checkpoint, the change it measured); the jobs store calls it inside the transactions that change a job and its run together
internal/insights      the stats Insights and Home show, the ledger, each job's figures and eval reports; owns no table and reads facts from the jobs store and the runs store, joining them in Go
internal/lessons       lessons from corrections, pure: which corrections on a merged job count (Corrections) and what a lessons pass proposes (Plan)
internal/lessons/store owns the lessons, their evidence and the merged jobs a pass read, recording what Plan decides
internal/traces        a job as one OpenTelemetry trace: the span model, derived span IDs and pure builders from stored facts (ADR 0011); its otlp package exports spans to an OTLP/HTTP collector
internal/database      opens SQLite or PostgreSQL, migrates the schema, and hands out the pool and transactions that each module's generated queries run on; it owns the leader leases and no module's tables
internal/identity      owns users, sessions, invites, API tokens and the state of a GitHub sign-in
internal/fleet         owns the runners: what each machine or cluster that asks for work last said about itself
internal/engine        the durable orchestrator (a DBOS workflow per job), run queue, leases, PR Steward, eval candidates, the lessons a lessons pass reads and records, and the worker that delivers the outbox (child jobs, messages on issues, the webhook, tracker updates, trace spans); turns what runners and forges report into events

internal/ship          merge-gate evaluation, check watcher, branch updates and merge handoff
internal/sources       schedules, Linear poller and the single intake path
internal/forge         the Forge interface, RepoRef, neutral pull request, check, merge and error states
internal/forge/github  the GitHub forge, through the gh CLI with no shell (its internal/ghclient)
internal/forge/forgejo the Forgejo forge, and a Forgejo's issues as a tracker, through its REST API with the bot's token
internal/orchestrator  the Orchestrator interface: start, signal and cancel a job; the engine holds the built-in and the durable adapters
internal/tracker       the Tracker interface: what the intake needs from an issue tracker, and nothing else
internal/githubapp     short-lived, one-repository tokens and bot identity from a GitHub App
internal/forgeauth     a step's forge variables and credential helper, scoped to the job's repository
internal/factory       loads pipelines, agents, prompts, scripts, skills, project overlays, automations and manifests; owns the saved automations, the projects added in the web app and the factory snapshots
internal/controlplane  HTTP routes, GitHub OAuth, 3-role RBAC, leader leases, MCP endpoint, live reload and embedded UI
internal/agentrunner   the runner daemon on api/runner/sdk, and the local, Docker, Kubernetes and E2B executors
internal/dockerrunner  hardened Docker / gVisor container execution and live event streaming
internal/kuberunner    gVisor Jobs, egress proxy, live event streaming and in-Job sandbox
internal/e2brunner     an E2B sandbox per run over E2B's HTTP API, live event streaming and the in-sandbox run
internal/runner        workspaces, steps, process supervision and the event log
internal/sandbox       the Seatbelt and bubblewrap sandboxes a local runner can confine its steps with
internal/harness       agent files, Claude Code, Codex, Pi and agy commands and stream formatters, and the ACP client
internal/triggers      cron schedule parsing
internal/updater       self-update from GitHub releases
internal/archtest      the dependency rule, checked against the import graph, and the rules that keep the code cheap to read: vocabulary, file size, module guides, test tiers and portable skills
internal/fakegh        a fake gh command for tests
internal/fakeforgejo   a fake Forgejo REST API for tests, optionally backed by a local Git remote
internal/fakee2b       a fake E2B control API and envd for tests, which runs each sandbox's process on this machine
```
