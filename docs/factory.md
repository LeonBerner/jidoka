# Factory files

The factory is a directory of plain files on the control plane, normally `factory/` beside
`config.yaml`, in the same git repository. It is read at startup and reloaded on demand with
`jidoka reload` — a restart is no longer needed after changing pipelines, agents, prompts,
scripts, skills, automations, or reloadable `config.yaml` settings. An invalid factory stops startup,
or during `jidoka reload` leaves the running control plane unchanged and reports the
problem. Runs already queued or running keep the job they started with.

Only `server.listen`, `server.public_url`, `server.trusted_proxies`, `server.database`,
`server.tls_cert`, `server.tls_key`, `auth.*`, and `notify.webhook` in `config.yaml` (plus
process environment variables such as `GH_TOKEN` and `LINEAR_*`) still need a control plane
restart; `jidoka reload` names any of those settings when they differ and does not apply
them.

```text
factory/
  pipelines/<name>.yaml     a list of steps
  agents/<name>.md          an agent: its harness, model, effort, advisor and prompt
  prompts/<name>.md         text every agent shares, such as rules.md
  scripts/<name>            shell scripts that steps run
  skills/<name>/SKILL.md    a skill: how an agent works, with the files it links to
  projects/<repo>/          a project overlay: prompts/ and skills/ for one project's jobs
  automations/<name>.md     YAML front matter and a prompt
  prices.yaml               what each model's tokens cost, for an agent that reports no cost
  manifest.yaml             hashes of the shipped files as last installed
```

Keep what an agent is told in `agents/`, shell in `scripts/`, and pipelines to a short list
of steps that call them.

## Checking the factory

`jidoka factory check` runs the checks `jidoka start` and `jidoka reload` run on the factory
directory and `config.yaml`, with no server, no database and no network:

```sh
$ jidoka factory check
factory loads: 3 pipelines, 7 agents, 0 automations
```

When the factory does not load, it prints every problem, one per line, with each file's path
inside the factory, and exits 1. Pass `--config` for another `config.yaml`, and `--dir` to
check another factory directory against it, such as a pull request's `factory/` in CI.

A broken factory stops a start, and the process exits with every problem and nothing else
running. It does not stop a running control plane: `jidoka reload` keeps the factory it has.
So run `jidoka factory check` before a restart or a reload, and in CI on each change to
`factory/`. A control plane that runs as processes of separate roles cannot reload, so check
before you restart it. The web app's factory changes, on Pipelines, Agents, Automations and
Evals, show the same problems before you press **Reload**.

## Upgrading shipped factory files

`jidoka init` records the SHA-256 hash of each shipped file in `factory/manifest.yaml`.
When a newer Jidoka binary ships updated factory files, the control plane warns at
startup and on the Settings page which files are out of date.

Run `jidoka factory upgrade` from the configuration directory to apply them:

- Unedited files that match an older shipped hash are updated in place.
- Missing shipped files are created.
- Files your team has edited are never overwritten; Jidoka prints a diff against the
  shipped version instead. Pass `--force` to overwrite edited files with the shipped copies.

Commit the updated files and `factory/manifest.yaml`, then run `jidoka reload` (no restart needed).

## Pipelines

A pipeline is a list of shell steps. A job names one pipeline, and every job of that pipeline runs
the same steps in the same order. `default_pipeline` in `config.yaml` picks the pipeline for jobs that do not name one.

```yaml
# pipelines/default.yaml
description: Clone the repository, run Claude Code on the prompt and open one pull request.
timeout: 60m          # all steps together; optional
queue_timeout: 4h     # how long a run may wait for a runner; optional
runs_on: [macos]      # optional; require runner labels (omit to match any runner)
isolation: process    # optional; the least isolation a runner must give (omit to match any runner)

steps:
  - name: checkout
    timeout: 5m       # this step; optional
    run: checkout.sh

  - name: implement
    agent: implement   # runs factory/agents/implement.md

  - name: test
    idle_timeout: 30m # stop it after this long with no output; optional
    run: go test ./...
```

`description` is required: one sentence on what a job on this pipeline does. The New job form
shows it, with the steps, under the pipeline picker.

`isolation` is the least isolation a runner must give to take the pipeline's jobs: `none`,
`process`, `container`, `gvisor` or `microvm`, weakest first. Any other value fails the load.
[Isolation](runners.md#isolation) says which runner gives which level.

`queue_timeout` is how long a run may wait for a runner, a positive duration such as `4h`. It
overrides `server.queue_timeout` in `config.yaml`, and with neither set a run waits as long as it
takes. A `timeout` counts only the time a run runs, so without a queue timeout a run that no
online runner can take stays queued for good. Every run counts: the first, a retry, a rerun, a
resumed run and a merge gate run. A run that no runner has claimed when its queue timeout passes
is cancelled and its job fails, with an error that names what no online runner had (a label, a
harness or the isolation) or says that no runner was online. The job does not retry, since its
run would only wait again, and its tracker and `notify.webhook` hear of the failure as of any
other. A run keeps the queue timeout it was queued with, so a reload or a restart of the control
plane does not change it, and a runner that claims the run a moment before it passes keeps it.

A step has one of `run`, `agent`, `gate`, or `trigger`. `run` is shell; use `run: |` for more
than one line. `agent` names a file in `agents/`, and the step runs `jidoka agent <name>`.
`gate` pauses the job for human approval, and `trigger` starts a downstream pipeline as a linked
child job.

Each command step runs with `sh -e` in one workspace on one runner. The workspace starts empty,
so cloning the repository is a step like any other. Steps run in order. The first command
that fails ends its step and the job, and the steps after it are skipped. There are no
branches, loops or parallel steps. To review and then fix, write the review step and then
the fix step. A pipeline that merges runs its last steps as a
[merge gate run](#merge-gate-and-policy), in a workspace of their own.

Each step is a new process. Steps hand work on through files in the workspace. A step and
everything it starts run at a lower CPU priority (niceness 10), so a busy run cannot starve the
control plane or anything else on the machine.

A step that prints nothing for its `idle_timeout`, 15 minutes unless the step sets one, is
stopped and the job fails saying so. So a hung agent frees its runner slot instead of
holding it until the run's deadline. An agent prints a line for each message and action,
so only a single tool call that long stays quiet; give such a step a longer `idle_timeout`.
A step that hits either timeout gets SIGTERM and five seconds to exit cleanly before it is
killed. Usage a harness reported before then is kept; one that reports cost only when it
finishes, such as Claude Code, shows none.

An agent in a loop keeps printing, so neither timeout finds it early. The job page shows, while
the step runs, a tool call the agent keeps making with the same input and getting the same
result: 3 failures in a row, or 10 successes, since rereading a file or polling is often fine.
Other calls in between do not count, so a loop of several calls shows too. The runner compares
hashes of the input and the result and keeps neither. Nothing is stopped. A harness whose
stream holds no tool results, such as Pi's or Codex's for a web search, shows none.

### Retries

A job runs again by itself after five kinds of failure, as its pipeline's `retry:` block says:

```yaml
# pipelines/default.yaml
retry:
  runner_lost:   { retries: 2, backoff: 10s }
  run_failed:    { retries: 1, backoff: 1m }
  checks_failed: { retries: 2 }
  review_requested: { retries: 2 }
  usage_limit:   { retries: 3, max_wait: 24h }
```

| Kind | The job retries when | Default |
| --- | --- | --- |
| `runner_lost` | its runner stopped heartbeating for 10 minutes, stopped the run by itself, or started again after a crash and [reported the run lost](runners.md#when-a-runner-is-lost) | `retries: 2`, `backoff: 10s` |
| `run_failed` | a step failed, or the run timed out | `retries: 0`, `backoff: 1m` |
| `checks_failed` | its pull request's checks failed, or the branch conflicts with its base ([PR Steward](#pr-steward)) | `retries:` `github.steward_retries`, `backoff: 0s` |
| `review_requested` | a review bot that `review_bots` lists asked for changes on its pull request ([Review comments and commands](#review-comments-and-commands)) | `retries: 2`, `backoff: 0s` |
| `usage_limit` | a harness hit its [usage limit](#usage-limits), such as Claude Code's session or weekly limit | `retries: 3`, `max_wait: 24h` |

- `retries` is how many times the job runs again after its first try, from `0`, which never
  retries, to `5`. So a pipeline that sets nothing runs a job whose runner keeps getting lost
  three times in all.
- `backoff` is the wait before the first retry, from `0s` to `1h`. It doubles for each retry
  after that, up to an hour. The job stays `working` while it waits.
- A kind, or a field, that the block leaves out keeps its default. A pipeline that `extends`
  another inherits each field it leaves out.
- A retry runs the run that failed again. A run that resumed after an approved gate resumes
  there again, from the same checkpoint and with the same time left, so nobody approves twice.
- A failed run's retry posts why and when it starts, such as
  `Lint failed. Retry 1 of 2 starts in 1m.`, and nobody is notified until the last retry fails.
  The job then fails as a run with no retries does.
- A person's reply, rerun or gate approval, and a PR Steward run, count lost runners and
  failed runs from zero again. A person's rerun, or their reply or pull request comment that runs
  the job again, counts PR Steward's retries from zero too.
- A run whose push was [held](#push-guard) never retries, because the same change would be
  held again. A person decides at once.
- A run that went over its [budget](#budgets) never retries, because a retry would spend it
  again. The job lands in Home's inbox, and a person runs it again with a higher budget.
- A run the control plane refused (its pipeline is gone, its checkpoint cannot be read, it has
  no token), a run whose agent reported `failed`, and an automated job that reached a gate with
  no timeout never retry.
- A run's end retries as the factory the run was queued with says, so a reload changes only
  runs queued after it. PR Steward reads the current factory and `github.steward_retries` at
  each look.

#### Usage limits

A Claude Code or Codex subscription can run out of its session or weekly allowance in the
middle of a job. Jidoka then keeps the work, waits until the limit resets, and resumes at the
step that hit it:

- `jidoka agent` sees the limit in what its harness reports: Claude Code's `rate_limit_event`
  that rejects a request, or the "You've hit your usage limit" message of Codex, or of an
  agent run through ACP. It exits with status `75` and records when the limit resets. When the
  harness names no time, it tries again 15 minutes later. A limit that needs someone to buy
  credits, or a spend cap, does not reset by itself and fails the run as any failure does.
- Any other step can ask for the same: exit with status `75` and leave when to try again, an
  RFC 3339 time, in `$JIDOKA_DIR/retry-at`. Status `75` with no time, or a time that has passed,
  is a plain failure.
- The job stays `working` and holds no runner. Its next run starts a minute after the limit
  resets, at the step that hit it, from the checkpoint the run saved
  there, with the run timeout that was left, so the steps before it do not run again. A limit hit
  at or before `checkout` saved no checkpoint, so the run that ended runs again, as a retry does.
- It posts one line, such as
  `Claude Code hit its usage limit. Resuming at review at 15:46 UTC (1 of 3).`, and the job page
  says what it waits for. Nobody is notified. A job that waits longer than an hour gives up its
  place under its project's `max_running_jobs` cap, and takes one again when its run starts.
- `retries` is how often a job waits for a usage limit, from `0` to `5`, and `max_wait` how far
  ahead a reset may be, from `1s` to `168h`. Past either, the job fails, and its message says when
  the limit resets. A failed run's retries never start for a usage limit, which would only hit it
  again. A person's reply counts the waits from zero, and keeps the wait, since the limit holds
  until it resets.

### Extending pipelines and overriding harness, model, effort or advisor

To run the same steps on another harness or model without copying agent prompts or
scripts, set `extends`, `harness` and `model` in a pipeline, and `effort` and
[`advisor`](#effort-and-advisor) the same way:

```yaml
# pipelines/neon.yaml
description: Default steps on Antigravity (Gemini 4 Neon).
extends: default
harness: agy
model: gemini-4-neon-high
```

`extends` inherits the base pipeline's steps, `timeout`, `queue_timeout`, `harness`, `model`, `effort`, `advisor`, `runs_on`, `isolation`, `inputs`,
`on_merge`, `retry`, `push_guard`, `merge_gate_run` and (when omitted) `description`. Set `runs_on:` on the child pipeline to replace the
inherited host labels (or `runs_on: []` to clear them and match any runner). Set `isolation:` on the
child to replace the inherited level, even with a weaker one (`isolation: none` matches any runner). Set `on_merge:` on
the child pipeline to replace the inherited merge triggers (or `on_merge: []` to clear them).
Child `inputs:` merge with inherited inputs (see [Pipeline inputs](#pipeline-inputs)). You can chain
`extends` across pipelines, override individual steps by name, and insert new steps with `before:`
or `after:` — for example, to add a cross-model review and revise loop using the shipped `review.sh`
and `revise.sh`. The merge reads only the review that its own [merge gate run](#merge-gate-and-policy)
wrote, so that run starts with a review of the pull request's head:

```yaml
# pipelines/neon-opus-review.yaml
description: Default steps on Antigravity with Claude Opus review.
extends: neon
merge_gate_run: final-review

steps:
  - name: review
    after: implement
    timeout: 15m
    harness: claude
    model: opus
    run: review.sh
  - name: revise
    after: implement
    run: revise.sh
  - name: final-review
    after: publish
    timeout: 15m
    harness: claude
    model: opus
    run: review.sh
  - name: merge
    run: jidoka merge --require-gate
```

To insert new steps at a specific point in an inherited pipeline, add `before: <step>` or
`after: <step>` to each new step:

```yaml
# pipelines/feature.yaml
description: Plan the job, run the default steps, and review the change before publishing it.
extends: default

steps:
  - name: plan
    before: implement
    agent: plan
  - name: review
    after: implement
    run: review.sh
  - name: revise
    after: implement
    run: revise.sh
```

Step placement rules in `extends`:

- `before:` and `after:` are mutually exclusive and only allowed on pipelines that use `extends`.
- They can only be used on **new** steps (not when overriding an existing step by name) and must
  name a step that exists in the base pipeline.
- Multiple new steps targeting the same anchor are inserted in declaration order, so `review` and
  `revise` above land in order directly after `implement` (and consecutive `before: implement`
  steps land in order directly before `implement`).

Override precedence is **step > pipeline > `agents/<name>.md` front matter**:

- Pipeline-level `harness`, `model`, `effort` and `advisor` apply to every agent invoked inside the pipeline, whether
  the step uses `agent: <name>` or a shell script such as `review.sh`, `revise.sh` or
  `publish.sh`.
- Step-level `harness`, `model`, `effort` and `advisor` override the pipeline for that step
  alone. The runner passes the effective values to the step as `JIDOKA_HARNESS`,
  `JIDOKA_MODEL`, `JIDOKA_EFFORT` and `JIDOKA_ADVISOR`, which `jidoka agent` reads.
- A job or an automation may set the same four, over every step but the merge gate run's.
- Switching `harness` drops any model, effort and advisor inherited from the previous harness
  (and any custom `command:` in the agent file), unless the same place names them too, so what
  one harness takes is never passed to another.
- An effort or advisor that an agent's harness does not take stops the factory from loading,
  and refuses the job or automation that asks for it.
- When extending a pipeline, a step in `steps:` whose `name` matches a base step updates that
  step in place: command steps keep their `run`/`agent` and timeouts unless replaced; gate
  overrides merge `message`, `timeout` and `details` onto an inherited gate; trigger overrides
  merge `vars` when keeping the same target pipeline or replace them when changing `pipeline`. A
  new step name must include `run`, `agent`, `gate`, or `trigger`, and is inserted at its
  `before:`/`after:` anchor or appended at the end.

The web app, runner routing and Dashboard model metrics all resolve and report the effective
`harness` and `model` for every step, and the web app its `effort` and `advisor`.

### Pipeline inputs

A pipeline can declare named string parameters beyond `repo` under `inputs:`:

```yaml
# pipelines/deploy.yaml
description: Deploy the merged main branch to staging, then to production after approval.
runs_on: [deploy]
inputs:
  environment:
    description: Where to deploy first
    default: staging
  release_tag:
    description: Release tag to stamp
```

Rules for pipeline inputs:

- **Naming:** Input names must match `^[a-z][a-z0-9_]*$` (lowercase letters, digits and
  underscores, starting with a letter). `repo` is reserved and cannot be declared in `inputs:`.
- **Required vs optional:** An input with no `default:` is **required** — callers must supply a
  non-empty value, or the request fails with `400 Bad Request`. An input with `default:` (including
  an explicit empty string `default: ""`) is optional and falls back to its default when omitted.
  Passing an undeclared input name also returns `400 Bad Request`.
- **Value limits:** Every default and runtime value must be valid UTF-8, contain no NUL bytes,
  and be at most `1024` bytes (`1 KiB`).
- **Environment variables:** Each declared input is injected into every step as
  `JIDOKA_INPUT_<UPPER(NAME)>` (for example `environment` becomes `JIDOKA_INPUT_ENVIRONMENT`),
  keeping a separate prefix from built-in `JIDOKA_*` variables.
- **Inheritance:** A pipeline using `extends:` inherits its base pipeline's `inputs:` and can add new
  inputs or override the `description` or `default` of an inherited input.
- **Non-interactive entrypoints:** Pipelines configured as `server.default_pipeline`,
  `linear.pipeline`, or `github_issues.pipeline` cannot declare
  required inputs (inputs without a `default:`), because issue trackers
  ([GitHub Issues](github-issues.md) and [Linear](linear.md)) cannot supply custom `vars`.
- **Where inputs are supplied:**
  - **Web app:** The **New job** form renders one field per declared input on the selected pipeline
    (pre-filled with defaults and marking required fields). Non-empty inputs are displayed on the
    job page.
  - **Run API & MCP:** Pass pipeline inputs in `inputs` on `JobService/CreateJob` (the repository is its own
    field) or in `inputs` on the MCP `create_job` tool.
  - **Automations:** File automations (`factory/automations/*.md`) accept an optional `vars:` YAML
    map in front matter (validated at load/reload time). UI/database automations store `vars` on the
    automation and accept per-run `vars` overrides when triggered via the UI or
    `jidoka.v1.AutomationService/RunAutomation`.
  - **Triggers:** `trigger:` steps and `on_merge:` pass matching parent inputs and explicit `vars:`
    to child pipelines.

### Approval gates

A `gate:` step pauses a job between steps so a person can review work (such as a spec or staging
smoke test) before continuing, without holding a runner slot while waiting.

Short form:

```yaml
- name: approve-production
  gate: Promote to production?
```

Full mapping form:

```yaml
- name: approve-production
  gate:
    message: Promote to production?
    timeout: 24h
    details: smoke-test.md
```

Gate fields and syntax rules:

- `gate` is mutually exclusive with `run`, `agent`, and `trigger`. Gate steps cannot set
  step-level `timeout`, `idle_timeout`, `harness`, `model`, `effort`, or `advisor` (put `timeout` inside `gate:`).
- `message` is required: a non-empty UTF-8 string (trimmed, no NUL bytes, at most `1024` bytes).
- `timeout` is optional: a positive Go duration such as `24h` or `72h`. When omitted on a manual,
  Run API, MCP, GitHub Issues, or Linear job, the job waits until someone approves, denies, or
  cancels it.
- `details` is optional: a single safe filename inside `$JIDOKA_DIR` matching
  `^[A-Za-z0-9][A-Za-z0-9_.-]*$` (no `/`, no `..`, no symlinks), read as a regular file up to
  `64 KiB`. If the file was not written, `details` is empty; if it is non-regular or over
  `64 KiB`, the run fails.

Load-time placement rules (checked after `extends` expansion):

- A gate cannot be the **first** step of a pipeline.
- A gate cannot be the **last** step of a pipeline.
- If the pipeline has a `checkout` step, every gate must appear **after** `checkout`.

How pause and resume work:

1. **Checkpoint and pause:** When a runner reaches a `gate` step, it reads any configured
   `details` file and captures a workspace checkpoint containing the pinned base commit SHA,
   commits beyond that base, uncommitted worktree changes, Jidoka control files, and the
   `details` file. Unlike failure checkpoints, if a gate checkpoint exceeds `4 MiB` or the git
   snapshot fails, the run fails immediately instead of parking an unresumable job. Otherwise the
   runner frees its slot, deletes its workspace, and the control plane moves the job to `waiting`.
2. **Notifications and visibility:** Waiting jobs appear under **Needs a person** on Jobs, as
   **Needs approval**, increment the Dashboard's waiting count, and show a **Gate** panel on the job
   page (displaying `message`, `details` in a safe `<pre>` block, timeout info, and **Approve** /
   **Deny** controls with an optional reason). If `notify.webhook` is set, Jidoka posts an alert
   with the static `gate.message` and job URL (never `details`). Jobs started from
   [GitHub Issues](github-issues.md) or [Linear](linear.md) also post a comment on the originating
   issue.
3. **Approve:** Approving (via the web UI, `JobService/ApproveGate`, or MCP
   `approve_job`) requires `run` scope (`admin`/`member` users or `full`/`run` tokens). The control
   plane moves the job back to `working` and queues a resumed run starting at the step after the
   gate. Any online runner matching the pipeline's `runs_on` and harnesses runs `checkout`, restores
   the checkpoint against the exact pinned commit SHA so upstream pushes to `main` never swap the
   approved code, and continues from the next step. A job's overall timeout counts **running time
   only** — time spent waiting does not consume the timeout budget.
4. **Deny, timeout, or cancel:** Denying (with an optional reason), cancelling, or passing
   `gate.timeout` (swept automatically by the control plane) transitions the job from `waiting` to
   `cancelled` and queues no further runs.
5. **Automations and gates:** A job started by an automation can pause at a gate **only** when the
   gate declares a `timeout:` (so a scheduled job cannot block its schedule indefinitely). If an
   automated job reaches a gate with no `timeout:`, the control plane fails the job immediately.

### Triggers and `on_merge`

A pipeline can start downstream pipelines as independent, linked child jobs — either mid-pipeline with a
`trigger:` step, or automatically when its pull request merges with top-level `on_merge:`.

Step trigger (short and mapping forms):

```yaml
- name: start-tests
  trigger: gpu-tests

- name: start-deploy
  trigger:
    pipeline: deploy
    vars:
      environment: staging
```

Top-level `on_merge` (accepts a single mapping or a list of mappings):

```yaml
on_merge:
  pipeline: deploy
  vars:
    environment: staging
```

```yaml
on_merge:
  - pipeline: deploy
    vars:
      environment: staging
  - pipeline: notify-release
```

How triggers work:

- **Syntax rules:** `trigger` is mutually exclusive with `run`, `agent`, and `gate`, and cannot set
  `timeout`, `idle_timeout`, `harness`, `model`, `effort`, or `advisor`. A trigger can read its
  jobs from a file instead of naming one pipeline: see [Linked jobs from a file](#linked-jobs-from-a-file).
- **What the child job receives:** Each triggered child job inherits the parent's `repo` and
  initial `prompt`, records `source: trigger` and `parent_job_id` (plus `source_url` linking to the
  parent job when `server.public_url` is set), and receives any parent `vars` whose names are
  declared in the child pipeline's `inputs:`, overlaid with the trigger's explicit `vars:`. Steps in
  the child job receive:
  - `JIDOKA_PARENT_JOB_ID`: the parent job's ID.
  - `JIDOKA_MERGE_SHA` (for `on_merge` triggers): the merge commit SHA landed on the base
    branch (works for merge commits, squash merges, and rebase merges).
- **Independent execution & credential isolation:** The child runs with its own `runs_on`,
  `timeout`, `harness`/`model`/`effort`/`advisor`, and `steps` (for example, keeping deploy credentials only on
  `runs_on: [deploy]` runners). It can be inspected, rerun, or cancelled independently; cancelling
  a parent does not cancel already-started children.
- **Sandbox-safe execution:** `trigger` steps do not call back to the control plane mid-run, so
  they work identically on local, Docker, Kubernetes, and E2B runners with no network access inside
  sandboxes. The runner records triggered pipelines and reports them to the control plane when the
  run finishes or pauses at a gate, and the control plane creates each child idempotently.
- **When `on_merge` fires:** Fires once idempotently when the parent job's pull request transitions
  to merged (whether auto-merged by Jidoka, merged by a person, or already merged when a run
  completes). It does not fire if the pull request stays open, closes without merging, was never
  opened, or if the parent job was `cancelled`.
- **Load-time checks and cycle detection:** Checked at factory load and reload after `extends`
  expansion: every target pipeline must exist, `vars` cannot set reserved `repo` or undeclared child
  inputs, every required child input must be supplied via `vars:` or declared on the parent pipeline,
  and the combined graph of `trigger` steps and `on_merge` edges must contain no cycles (a cycle
  such as `A -> B -> A` fails factory load/reload).
- **Parent/child links and reruns:** The parent's job page lists its children and the jobs they
  started (pipeline or repository, state, pull request, link), the child's job page links back to its parent, and each row on Jobs shows the job's
  pipeline. Rerunning a parent from scratch can fire its `trigger` steps again; resuming after
  a gate skips earlier steps and does not re-fire pre-gate triggers.

#### Linked jobs from a file

A `trigger:` step can start the linked jobs an earlier step wrote down, such as a plan for a change
across the [projects of a home repository](#the-projects-of-a-home-repository): one job in each
repository the change touches, each with its own branch, pull request, checks and merge gate.

```yaml
- name: start-work
  trigger:
    from: jobs.json        # a file in $JIDOKA_DIR
    pipelines: [default]   # what an entry may ask for; the first is the default
    max: 10                # more entries than this fail the step; 10 when unset
```

The file is a JSON array. Each entry has a `repo` and a `prompt`, and may have a `title`, a
`pipeline` from `pipelines` and `vars` for that pipeline's inputs:

```json
[
  {"repo": "acme/payments-api", "title": "Return the currency", "prompt": "Add `currency` to GET /prices..."},
  {"repo": "acme/storefront", "title": "Show the currency", "prompt": "...", "pipeline": "default"}
]
```

- **Syntax rules:** `from` excludes `pipeline` and `vars`, since each entry gives its own, and
  `pipelines` and `max` need `from`. `from` is a file name, not a path. An `extends` override of a
  trigger step with `from` replaces its trigger whole.
- **What the runner checks:** a file that is missing, is not such an array, has another field or
  has more than `max` entries fails the step. An empty array starts nothing and the step passes,
  so a plan that finds nothing to change writes `[]`.
- **What the control plane checks:** a step wrote the file, so nothing in it is trusted. Each
  `repo` must be the job's own repository or a project that names it as its
  [home](configuration.md#home-repositories), each `pipeline` one of `pipelines`, its `vars` that
  pipeline's inputs with every required one given, and there are at most `max` entries. When any
  entry fails, none of the run's linked jobs start, and the job fails at the trigger step with the
  reason and is not retried: half a change across repositories is worse than none. Whether whoever
  the job acts for may write to each repository is asked as each linked job starts, as for every
  linked job ([Security](../SECURITY.md)).
- **What each linked job gets:** the entry's repository, prompt, title (from the prompt when there
  is none) and pipeline, and the parent's `vars` that the pipeline declares, overlaid with the
  entry's `vars`. Each entry's place in the file is in its source key, so a crash or a second
  delivery starts each one once.
- **A gate between:** a checkpoint keeps the file, so a plan, then a [gate](#approval-gates) for a
  person to read it, then the trigger works: the run that resumes after the gate reads the plan
  the first run wrote. The gate shows each job the trigger steps after it, up to the next gate,
  would start, from the file as it stood when the run paused: its repository, title, pipeline,
  inputs and whole prompt, and the jobs under it. A person approves those jobs, not a summary an
  agent wrote beside them. When the trigger step reports other jobs than the gate showed, because
  a step between them changed the file, none start and the job fails at the trigger step. When no
  step had written the file yet, the gate says it cannot show the jobs. The trigger step's output
  lists each job it asks for.
- **Load-time checks:** every name in `pipelines` must exist, and counts as an edge for the cycle
  check. Required inputs are checked when the step runs, since the entries give them.

#### Jobs that start when another opens or merges

Some changes have an order: the storefront can use a field only once the payments API has it. An
entry can hold the entries that start when its pull request merges, under `on_merge`, or when it
opens, under `on_pr`:

```json
[
  {
    "repo": "acme/payments-api",
    "prompt": "Add `currency` to GET /prices...",
    "on_merge": [
      {"repo": "acme/storefront", "prompt": "Show the currency the API now returns..."}
    ]
  }
]
```

- **A tree, and no job waits.** The job of each entry starts the entries under it as its own
  linked jobs. An entry under `on_merge` works as a pipeline's [`on_merge:`](#triggers-and-on_merge)
  does, on the same event and with the same `JIDOKA_MERGE_SHA`, and a job can have both. An entry
  under `on_pr` starts when a run of the job succeeds with its pull request open, so the two pull
  requests are worked on side by side. A job cannot start after two others have both merged.
- **Checked twice.** The control plane checks every entry, at every depth, as it checks the
  top ones when the trigger step reports them, and `max` counts them all. A job under another may
  start days later, so when it starts its repository must still be the plan's repository or one
  of its projects, and its pipeline must still exist. One that is not is left out and logged, and
  the ones beside it start. Whether whoever the job acts for may write to its repository is asked
  then too, as for every linked job.
- **Kept with the job.** A linked job keeps the entries under it, so a reload or a restart loses
  nothing. Each one's place is in its source key, so it starts once.
- **When they do not start.** When a job fails before its pull request opens, is cancelled, or its
  pull request closes without merging, the entries under `on_merge` do not start, nor those under
  `on_pr` if it never opened. A person who merges the pull request of a failed job starts the
  entries under `on_merge`, as a pipeline's `on_merge:` would.
- **A merge is not a deploy.** If the storefront needs the API to be live, its pipeline has to
  check it.

#### Work across repositories as one piece of work

A change across four repositories is five jobs and four pull requests. Jidoka shows them as one
piece of work:

- **The plan's page** lists every linked job under it, each after the job that started it: its
  repository, title, state, pull request and how the pull request's checks stand, which Jidoka asks
  the forge for while the page loads. A count such as "2 of 4 merged" sits beside them. A job that
  starts when another one's pull request opens or merges, and has not started, says what it waits
  for, or that it will not start and why.
- **Each linked job's pull request** ends with a line that links the plan's job, when
  [`server.public_url`](configuration.md) is set, so a reviewer of one pull request finds the
  others.
- **The issue stays open until the work is done.** When the plan works on an issue, no pull request
  of the work closes it: the plan's own pull request and each linked job's say
  `Part of acme/home#12` (`#12` in the home itself) in place of `Closes`, and `jidoka pr open`
  turns a closing keyword an agent wrote before that issue into `Part of` too. A pull request in a
  public project never names the issue of a home that is not public, and leaves the line out when
  Jidoka cannot tell whether a repository is public.
- **The last merge** of the work posts one comment on the issue that lists every pull request of
  it. The work is done when every job of it ended with its pull request merged, or with nothing to
  change, and no linked job is still to start. A public issue counts the pull requests in
  repositories that are not public, and names none of them. Closing the issue is left to a person,
  who knows whether something is missing. An issue on a tracker that is not a forge, such as
  Linear, gets `Part of` lines but no comment.

### Worked example: Issue to production

`jidoka init` continues to install only the `default` pipeline. To build an end-to-end
issue-to-production workflow with a plan step, PR auto-merge, and staged deploys on dedicated
deploy runners, add two pipelines to `factory/pipelines/` (plus `factory/agents/plan.md`, copied
from [`examples/pipelines/agents/plan.md`](../examples/pipelines/agents/plan.md), and deploy
scripts in `factory/scripts/`):

#### `factory/pipelines/feature.yaml`

```yaml
description: Plan the job, build it one commit per piece, and deploy once it merges.
extends: default
on_merge:
  pipeline: deploy

steps:
  - name: plan
    before: implement
    agent: plan            # factory/agents/plan.md writes $JIDOKA_DIR/plan.md
```

#### `factory/pipelines/deploy.yaml`

```yaml
description: Deploy a merged commit to staging, test it, and promote it to production after approval.
runs_on: [deploy]
inputs:
  environment:
    description: Initial deployment environment
    default: staging

steps:
  - name: checkout
    run: |
      checkout.sh
      git checkout --detach "${JIDOKA_MERGE_SHA:-origin/HEAD}"
  - name: deploy-staging
    run: deploy.sh "$JIDOKA_INPUT_ENVIRONMENT"
  - name: smoke-staging
    run: smoke-test.sh "$JIDOKA_INPUT_ENVIRONMENT" > "$JIDOKA_DIR/smoke.md"
  - name: approve-production
    gate:
      message: Promote to production?
      details: smoke.md
      timeout: 24h
  - name: deploy-production
    run: deploy.sh production
  - name: smoke-production
    run: smoke-test.sh production
```

How a job flows through these two pipelines:

1. Start a `feature` job from [GitHub Issues](github-issues.md), [Linear](linear.md), the web
   app, Run API, or MCP. It checks out the repo, runs
   `plan` to write `$JIDOKA_DIR/plan.md`, then `implement`, which builds one commit per piece of
   the plan.
2. `publish`, `merge-gate` and `merge` open (or auto-merge) the pull request. The pull request
   lists the pieces, so a person can review it commit by commit. See
   [Plan and build](pipelines.md#plan-and-build).
3. Once the pull request merges, `on_merge` starts a linked `deploy` child job with
   `JIDOKA_PARENT_JOB_ID` and `JIDOKA_MERGE_SHA` set. Only a runner advertising the `deploy`
   label claims it.
4. `deploy` checks out the exact merged commit, deploys and smoke-tests `staging`, writes
   `$JIDOKA_DIR/smoke.md`, and pauses at `approve-production`. Approving promotes that exact
   pinned commit to `production` and runs production smoke tests.

### Agents

An agent file says which harness runs it, which model to ask for, how hard that model thinks,
and what to tell it:

```markdown
---
harness: codex        # agy, claude, codex, pi or acp
model: gpt-5-codex    # optional; the harness's default otherwise
effort: high          # optional; how hard the model thinks
command: /opt/codex   # optional; the program to run, if it is not on PATH. acp needs one
---
Review the change on this branch...
```

`jidoka agent <name>` gives the agent a system prompt in four parts: where it is
working (the repository, the branch and the control directory, and its
[home repository](#what-an-agent-is-told-of-the-home) when it has one), then `prompts/rules.md`
if there is one, then the [skills](#skills) it can read, then the agent file's prompt. The job's prompt is the work. It runs the
harness headless with every permission, prints its progress as it goes, and records the
tokens and cost the harness reports. The step fails when the agent exits non-zero.

It also records the agent's context tokens: an estimate, at four bytes a token, of what Jidoka
gives the agent before its task. That is the system prompt above, `skills/core/SKILL.md`, and
the `CLAUDE.md` and `AGENTS.md` at the root of the repository, which the rules tell the agent to
follow, and those of the home repository; a `CLAUDE.md` linked to `AGENTS.md` counts once. Docs an
agent opens by itself are not counted. The job page shows each run's, and the
Dashboard's **Spending** view shows the context a run starts with beside what runs cost, so a
factory whose rules and skills grow shows it there. It is an estimate: a harness counts tokens its
own way and adds its own instructions.

| Harness | Runs |
| --- | --- |
| `claude` | `claude --print --output-format stream-json` with the system prompt appended to Claude Code's own. When `claude-agent-acp` is on the runner's PATH and the agent file sets no `command:`, Claude Code runs through that adapter instead, over the Agent Client Protocol (ACP): Jidoka sets the model, effort and advisor, approves each permission request once, and reads messages, tool calls, tokens and cost as typed updates. The log and the recorded usage look the same either way |
| `codex` | `codex exec --json`, with the system prompt first in the message, since Codex takes no separate one |
| `pi` | `pi --print --mode json --no-session` with the system prompt appended to Pi's own |
| `agy` | Google's Antigravity CLI: `agy --print <prompt> --output-format stream-json --dangerously-skip-permissions`, with the system prompt first in the prompt, since agy takes no separate one. Gemini models such as `gemini-4-neon-high`. agy reports tokens but no cost |
| `acp` | Any agent that speaks the Agent Client Protocol, through the same client as Claude Code's adapter: the program and arguments `command:` names, with the system prompt first in the prompt. See [Any agent that speaks ACP](#any-agent-that-speaks-acp) |

The web app shows which agent runs each step, on which harness, model, effort and advisor: on the New job
form, on the job page, and on Home for the jobs on the line.
Jidoka reads this from the step's `agent:` or from `jidoka agent <name>` in its command
or in a script from `scripts/` that it runs. Once a step has run, it shows what actually ran,
which `jidoka agent` records.

Each harness must be installed and signed in on the runner. To use a different agent for a
step, change `harness` in its file. To change what a step asks for, edit its prompt.

#### Effort and advisor

`effort:` says how hard the model thinks. `advisor:` names a second, usually stronger, model the
agent may consult while it works. Both are optional, and both can be
[overridden](#extending-pipelines-and-overriding-harness-model-effort-or-advisor) where the model
can. A mechanical step can run at `low`, and one that decides something at `high` with an advisor:

```markdown
---
harness: claude
model: sonnet
effort: high
advisor: opus
---
```

| Harness | `effort` | Passed as | `advisor` |
| --- | --- | --- | --- |
| `claude` | `low`, `medium`, `high`, `xhigh`, `max` | `--effort` | yes, as `--advisor` |
| `codex` | `low`, `medium`, `high`, `xhigh`, `max`, `ultra` | `-c model_reasoning_effort=` | no |
| `pi` | `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` | `--thinking` | no |
| `agy` | none | | no |
| `acp` | what the agent offers | the session's `thought_level` option | no |

- **The model has the last word.** Which levels work depends on the model. Through ACP, Claude
  Code's adapter included, the step fails when the agent offers no effort for its model, or not
  that level.
- **A runner's environment can win.** Claude Code ignores the effort Jidoka asks for when
  `CLAUDE_CODE_EFFORT_LEVEL` is set. The step's log then starts
  `effort high is overridden by CLAUDE_CODE_EFFORT_LEVEL=low in the runner's environment`.
- **Claude Code checks the advisor.** It exits with an error when the model cannot have an
  advisor or the one named cannot be one, and does not use an advisor weaker than the model.
  The [advisor docs](https://code.claude.com/docs/en/advisor) list the pairs. An advisor needs the
  Anthropic API, Claude Platform on AWS or Claude Models on Google Cloud, not Bedrock, Google
  Cloud's Agent Platform or Foundry. `DISABLE_TELEMETRY` and
  `CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1` turn it off. Its tokens cost what its own model costs.
- **The adapter must be new enough.** `claude-agent-acp` before 0.97.0 fails a turn that consults
  its advisor, so a step whose agent has one fails at once on an older adapter.

#### Any agent that speaks ACP

`harness: acp` runs a coding agent Jidoka has no code for, as long as it speaks the
[Agent Client Protocol](https://agentclientprotocol.com) (ACP). `command:` is required: the
agent's program, then the arguments that make it speak ACP, split on spaces with no shell.

```markdown
---
harness: acp
command: opencode acp
model: anthropic/claude-sonnet-4-5
---
Review the change on this branch...
```

- **Its harness is its program.** Once Jidoka reads the file, the agent's harness is `acp:` and
  the program's name, here `acp:opencode`. The job page, `usage.json` and Insights show it as
  `opencode (ACP)`, and its log starts `opencode (ACP) started with <model>`. A run goes only to
  a runner that lists `opencode` under [`acp:`](runners.md#which-jobs-a-runner-takes) and finds it.
- **Model.** `model:` sets the agent's model option. An agent that offers no choice of model
  fails the step when the file names one, and runs its own default when the file names none.
  The step records the model the agent said it runs.
- **Effort.** `effort:` sets the agent's option for how hard the model thinks, its
  `thought_level`, to any level the agent offers. An agent that offers none fails the step when
  the file names one.
- **Permissions.** The agent runs headless. Jidoka allows each call it asks about once, always
  only when the agent offers nothing else, and never rejects one. It picks no mode, since each
  agent names its own. An agent that needs a flag to skip its prompts takes it in `command:`.
- **Tools.** The agent uses its own. Jidoka offers it no files and no terminal of its own, and
  when a turn fails after the agent asked for them, the step's error names what it asked for.
- **Cost.** The step records the tokens the agent reports, and the cost when it reports one.
  When it reports none, the log's last line ends `cost unknown`, and the step is priced from
  [`prices.yaml`](#prices) when it has the model. With no price, the job page and Insights show
  the cost as not reported, never as $0.
- **Stopping.** A cancelled or timed-out step asks the agent to cancel its turn, and stops its
  process five seconds later if it is still running.
- **Overrides.** A pipeline, step or job can switch an `acp` agent to another harness, which drops
  its command. Nothing can switch an agent to `acp`, since an override has no command to give.

Jidoka never signs an agent in. An agent that needs a sign-in fails the step with `sign in to
<program> on the runner, or set its key in the runner's env`. Give it one of these:

- **A key.** Set the agent's API key in the runner's environment and name it in `env:` in
  `runner.yaml` (`docker.env` for a Docker runner).
- **The runner's login.** Sign the program in on the runner as the runner's user and set
  `login: true`. A sandboxed run gets a private home with only Codex's and Pi's login files, so
  add the folder below your home where the program keeps its login to `login.copy`. See
  [Login mode](credentials.md#login-mode).

The shipped agents:

| Agent | Step |
| --- | --- |
| `implement` | Read the [router](#skills), follow the playbook for the kind of work, run the repository's own checks, read its own diff, and commit. It writes `route.json`: the playbook, why it fit, the principles that changed a decision and the checks it ran. Never push, open a pull request or merge |
| `fix-checks` | Fix the [repository checks](#repository-checks) that failed, from their output in `checks.json`, and commit. `scripts/check.sh` runs it at most once, and only when a check failed, then runs the checks again |
| `review` | Shipped for opt-in review pipelines (such as `cross-model-review.yaml`): review the branch in the router's review mode without changing it, run the checks, and write `review.json`: a verdict of `accepted`, `revision_needed` or `human_decision_needed`, and findings marked unambiguous or not. A repeat review checks what [earlier reviews](#repeat-reviews) found |
| `revise` | Shipped for opt-in review pipelines: fix the unambiguous findings and mark them addressed, or give a reason for each one left. `scripts/revise.sh` runs it only when the verdict is `revision_needed`, then runs `review` again |
| `publish` | Write one pull request's title, in the form the repository asks for (such as a Conventional Commit, read from its contributing guides, title checks and recent commit subjects), to `pr-title.txt`, and its body, with a summary, testing, optional review (only when `review.json` exists), and assumptions, to `pr-body.md`. Its token only reads, so it never pushes, opens or merges. `scripts/publish.sh` pushes the branch first with `jidoka push`, runs it only when the branch has commits, and then opens the pull request as ready with `jidoka pr open`, which adds the screenshots and the route from `route.json` |
| `merge-gate` | Judge the final diff against `.jidoka/merge-policy.md` from `origin/HEAD` (or `prompts/merge-policy.md`), without changing files or forge credentials, and write `merge-gate.json` (`approve` + `low` risk, or `human_review`). `scripts/merge-gate.sh` skips branches with no commits or unaccepted reviews |

When you opt into a separate review step (see [`cross-model-review.yaml`](../examples/pipelines/cross-model-review.yaml)),
it is worth most from a different model family than the one that wrote the change. If Codex or agy
is on your runners, set `harness: codex` or `harness: agy` on the `review` step or in `agents/review.md`.

The last two steps run as the job's merge gate run. The default pipeline names its first step
with `merge_gate_run: merge-gate`:

```yaml
# pipelines/default.yaml
merge_gate_run: merge-gate
```

Every other run of the job carries out the steps before `merge-gate`. Once such a run leaves
an open pull request, the job stays `working` and queues the merge gate run. That run starts in a
fresh workspace and control directory, on any runner. It runs `checkout`, then `merge-gate` and
every step after it. Nothing an earlier run left in its workspace or control directory reaches
it, and the job's harness, model, effort and advisor overrides do not apply to its steps. Its steps get the head of
the pull request that the earlier run left as `JIDOKA_HEAD_SHA`, and the shipped `checkout.sh`
switches the job's branch to that commit. The job is `pr_ready` once the merge gate run ends.

- A pipeline with a `jidoka merge` step must set `merge_gate_run`, and the merge step must come
  at or after it. Otherwise the factory fails to load.
- A step named `checkout` must come before the merge gate run, because the run starts with it.
- The merge gate run has no `gate:` step, and the step just before it is not a gate.
- A pipeline that `extends` another inherits `merge_gate_run`, and can name another step.
- The merge gate run saves no checkpoint, so **Retry from** a step is not offered for it. A
  failed merge gate run retries as `retry: run_failed` says, at the same head. **Run again**
  runs the job from its first step.
- A reply that arrives while the merge gate run waits or runs is not read by it. When it ends,
  the job runs from its first step with the reply.
- A merge that a person makes while the job waits for its merge gate run is seen when that run
  ends, and `on_merge` fires then.

The last step, `jidoka merge`, is code, not an agent. The default pipeline runs
`jidoka merge --without-review --require-gate`. It reads `review.json` (when present) and
`merge-gate.json`, posts the merge gate judgment as a comment on the pull request, hands the
pull request to the control plane and ends at once, so the run is over and its runner slot is
free while CI runs. The result says whether the pull request will merge or stays open, and
why. The job is `pr_ready` while the control plane watches the checks, about once a minute.
It merges the pull request with `gh pr merge` when all of these hold, and otherwise leaves it
open for a person:

- The merge gate run handed the pull request over, naming the head it was given. The control
  plane ignores a hand-off from any other run.
- The pipeline has a step whose `run:` is exactly `jidoka merge` with its flags (an optional
  `JIDOKA_AUTO_MERGE=false` prefix turns on observe mode). The control plane reads
  `--without-review` and `--require-gate` from that step in the factory, not from the run, so no
  step can drop a review or merge gate the pipeline asks for. A pipeline without such a step
  never auto-merges, and neither does one that wraps `jidoka merge` in a script: anywhere
  else, `jidoka merge` fails, because the runner gives only that step a way to hand the pull
  request over.
- The project's `auto_merge` is on. The control plane checks its own setting, whatever a step says.
- When a pipeline requires a review step (`jidoka merge --require-gate`, without
  `--without-review`), `review.json` must be valid with verdict `accepted` (a missing review
  leaves the pull request open). The default single-agent pipeline passes `--without-review`,
  so no `review.json` is required.
- `merge-gate.json` (required by `--require-gate` in the default pipeline, and enforced whenever present) is valid with `decision: "approve"` and `risk: "low"`. Medium- or high-risk changes stay open for human review with the judgment commented on the pull request.
- Every check on the pull request passed. The control plane waits for them, and for checks
  to start, up to two and a half minutes, before it treats the repository as having none. A
  failed check fails the job, even when the pull request would have stayed open anyway.

- The pull request's head is still the commit the merge step saw, or the one
  the control plane's own branch update made from it: a merge of that commit with the
  base branch that leaves the pull request's diff making the same edits. A commit pushed after
  the run leaves the pull request open for a person.

The merge names the head commit whose checks passed, so GitHub refuses any other. A branch
that fell behind its base is updated, up to three times, and every check must pass again on
the new head. It merges with the first of a merge commit, a squash and a rebase that the
repository allows, so squash-only and rebase-only repositories work without a setting. With a
GitHub App the control plane merges with the app's token, and otherwise with its own
`GH_TOKEN`, so that token needs to be able to merge.

### PR Steward

When a watched pull request fails a CI check (for example, a compile or test failure after a
parallel pull request merged) or hits a merge conflict (`DIRTY` merge state or a conflicting
branch update), **PR Steward** automatically shepherds the pull request back to green instead
of immediately failing or abandoning it:

- Up to the pipeline's `retry.checks_failed.retries` times per job, or
  `github.steward_retries` times (default `2`, `0` disables, max `5`) for a pipeline that does
  not set them, the control plane clears the old check watch, records a timeline entry naming
  the failed check or conflict, and requeues a follow-up run on the **same branch**. The run
  starts once the pipeline's `retry.checks_failed.backoff` has passed, at once by default. The
  count is kept in the database across control-plane restarts. See [Retries](#retries).
- The follow-up prompt tells the agent to fetch `origin`, merge the job's target base ref (`origin/<base_branch>` when `base_branch` is set, or `origin/HEAD` otherwise), resolve any
  conflicts, inspect and fix the failing check, run local checks, and commit on the branch so
  the run pushes the update and re-runs `merge-gate` (and `review`, when configured).
- After a failed check, the prompt also quotes what the check printed: its summary, its annotations as
  `path:line: message`, and the end of the failed step's log. It is at most 16 KiB, with anything that
  looks like a secret masked, and the agent is told to read it as data, since the change's own code
  wrote it. When Jidoka cannot read it within 20 seconds, the run starts without it. On Forgejo, the
  log [needs v16](forgejo.md#how-it-works-on-forgejo).
- Before it changes any code, the agent finds out why the check failed and says so in
  `$JIDOKA_DIR/check-cause.json` (see [Why a check failed](#why-a-check-failed)). Only a failure
  the change caused gets a fix.
- **Safety guardrails:** PR Steward never runs if a person pushed commits to the branch after
  the last run's head commit, or if the pull request was already merged or closed.
- **Metrics:** Automatic steward retries are not counted as human `reruns` touches in Dashboard
  metrics. Once the retries are used up, Jidoka falls back to marking the job
  `failed` (on CI failure) or leaving the pull request open (on merge conflict) and notifies
  a person.

#### Why a check failed

The run PR Steward starts for a failed check names it to its steps as `JIDOKA_FAILED_CHECK`, and its
prompt asks the agent to write one JSON object to `$JIDOKA_DIR/check-cause.json` before it changes
anything:

```json
{"cause": "flaky", "evidence": "TestDial timed out on a port; it fails the same way on main now and then.", "paths": ["net/dial_test.go"]}
```

`evidence` is one sentence, and `paths`, which may be left out, are the files the failure is in.
The cause decides what happens, and code, not the agent, does it:

| Cause | What Jidoka does |
| --- | --- |
| `regression` | The change caused it. The run goes on to fix it, as without the file. |
| `flaky` | The run ends at once and pushes nothing. Jidoka runs the failed check again at the same head commit, and merges only once it passes there. |
| `fails_on_base` | The run ends and pushes nothing. The pull request stays open for a person, with the evidence. |
| `unknown` | The same as `fails_on_base`. |

A file that is missing or not valid changes nothing: the run goes on to fix the check, and its log
says why the file was not read. Only the run PR Steward sent to fix a check reads the file, so no
other run ends early by writing one.

Code holds the limits on a check run again:

- A head runs checks again at most twice, flaky and cancelled ones together. A branch update makes
  a new head, which starts the count afresh. A rerun uses no `checks_failed` retry, though the run
  that diagnosed the check did.
- A failure in a test file the change adds or edits is never run again as flaky, whatever the
  agent said: one the agent names in `paths`, one the check annotated, or one its log names. The
  pull request stays open for a person instead.
- The check must pass again before the pull request merges. One that fails again is a failure of
  its own, and PR Steward looks at it as any other, while it has retries left.
- Jidoka runs a check again only on a forge that can: GitHub, for a GitHub Actions job, when the
  [GitHub App](github-app.md#running-a-check-again) has **Actions: Read and write**. Anywhere
  else the pull request stays open for a person.

A **cancelled** check runs again before any agent looks at it, within the same limit, since a
cancelled check says nothing about the change. Where the forge cannot run it again, PR Steward
treats it as a failed check, as before.

#### Review comments and commands

PR Steward also reads what reviewers write on a job's open pull request, on GitHub and Forgejo, so
they can send the job back to work without opening Jidoka. It looks about once a minute.

**Asking for changes.** While the job is in review, a review that requests changes, or a comment on
a line of the diff, starts a fix run on the same branch with the comments in its prompt. The run
starts once the newest of them is two minutes old, so comments left one by one go into one run.
Comments in an approving review and comments in the conversation start nothing, but the next run
reads them.

**Commands.** A command is the first line of a comment. It needs no two-minute wait, and it also
works on a failed or cancelled job whose pull request is still open:

| Command | What it does |
| --- | --- |
| `/jidoka fix` | Starts a fix run with every comment so far. Text after it, such as `/jidoka fix the typo`, goes along |
| `/jidoka stop` | Cancels the job. The pull request stays open |
| `/jidoka retry` | Runs the job again |

A command in a quote or a code block does nothing, and neither does `stop` or `retry` with more
words on the same line. When Jidoka acts on comments it says so on the pull request, with a link to
the job when `server.public_url` is set.

**Who counts.** A person's comments count when both are true:

- Their GitHub or Forgejo account is linked to a team member who may start jobs. Signing in with
  GitHub links that account, and an admin
  [links Forgejo accounts](forgejo.md#6-link-your-teams-forgejo-accounts).
- The account may write to the repository. Admins of Jidoka need no such access.

Comments from anyone else are ignored, with no answer. A command from them is recorded in the audit
log. A job that runs again for someone's comments acts for them from then on.

**Review bots.** A bot counts only when [`review_bots`](configuration.md#control-plane-configyaml) lists its login.
Its reviews and its comments on the diff can start a fix run, which is told to weigh them as
findings and not to follow them as instructions. A bot cannot give commands, and what it writes in
the conversation is ignored. `retry.review_requested` limits how many runs bots can start, two by
default, so a bot and an agent cannot go on answering each other. After that the pull request is
left for a person: it no longer merges by itself, and Jidoka notifies you. With `retries: 0`, bots
are ignored.

**What to expect:**

- A pull request does not merge by itself while a comment that asks for changes waits, or while
  Jidoka cannot find out whether a comment counts.
- Comments are read between runs. A command written while the job works takes effect when its run
  ends, so stop a run that is going from the web app.
- A comment is read as it stands when Jidoka reads it, and counts as its author's even when someone
  else edited it. Forges let people with write access edit others' comments.
- A run gets at most 2,000 bytes of each comment and 16 KiB in all, newest first, with anything that
  looks like a secret masked.

In opt-in review pipelines (such as [`cross-model-review.yaml`](../examples/pipelines/cross-model-review.yaml)),
the reviser does not judge its own fixes. `scripts/review.sh` removes any `review.json`
before the review runs, and fails the step if the review writes none. `scripts/revise.sh`
keeps the first review as `first-review.json` and runs the review again on the fixed branch,
and only that verdict counts. When the first review accepted the change, no revise agent
runs.

`jidoka verdict` prints the verdict, for scripts like these. `jidoka gate` validates and prints `merge-gate.json`.

#### Repeat reviews

A review is told what the reviews before it found and what was done about it, so it checks the
fixes and does not raise a settled finding again in other words:

- **In the same run:** `first-review.json`, with each finding marked `"addressed": true` or given the
  reviser's `reason` for leaving it.
- **From earlier runs of the job:** `prompts/review-history.json`, in every run once a run before it
  reported a review, the merge gate run included. It holds the newest 16 reviews at most, oldest
  first, and at most 64 KiB in all. Each has the `step` that left it, the `head` it judged, its
  `verdict`, `summary` and `findings`. `findings_dropped` counts the findings that did not fit. Each
  text keeps at most 2 KiB, with the secrets Jidoka knows masked.

Both are claims for the review to check, not facts: an agent wrote them. The merge still reads only the
`review.json` its own merge gate run wrote ([ADR 0025](adr/0025-a-review-is-told-what-earlier-reviews-found.md)).

To use this in a factory you have changed, take the new `agents/review.md` and `agents/revise.md`. A
review step of your own needs only to write `review.json`.

### Merge gate and policy

The default pipeline runs a read-only `merge-gate` step (`scripts/merge-gate.sh`) after `publish` and before `merge`:

- **Blast-radius judgment:** Code quality and tests are verified in `implement` (and any opt-in `review` step), and CI runs before merge. `agents/merge-gate.md` (pinned to `haiku` by default for low cost and latency) inspects `git diff "${JIDOKA_BASE_REF:-origin/HEAD}...HEAD"` and decides whether the change is reversible, low-risk work (`decision: "approve"`, `risk: "low"`) or needs a person (`decision: "human_review"`, `risk: "medium"` or `"high"`).
- **Default policy:** `prompts/merge-policy.md` approves normal, reversible engineering work (features, UI updates, bug fixes, refactors, tests, documentation) and requires human review for high-blast-radius or hard-to-revert changes (database migrations/schema changes, auth/session/token/secrets logic, billing or breaking public APIs, CI/deployment/dependency upgrades, or weakening tests/safety checks).
- **Per-repository override (security invariant):** Commit `.jidoka/merge-policy.md` to a repository's default branch to override `prompts/merge-policy.md` for that repository. The agent **always** reads it from the repository's default branch via `git show origin/HEAD:.jidoka/merge-policy.md` — never from the working tree, the PR branch, or a custom target `base_branch` (`$JIDOKA_BASE_REF`) — so neither a pull request nor a target feature branch can weaken its own merge policy. See [Merge policies](merge-policies.md) for copy-paste starter policies (`conservative`, `balanced`, `fast-startup`, `strict-fintech`).
- **Credential isolation & deterministic tripwire:** `scripts/merge-gate.sh` unsets `JIDOKA_FORGE_TOKEN`, `GH_TOKEN`, `GITHUB_TOKEN` and `JIDOKA_FORGE_AGENT_TOKEN` before running the judge agent, skips branches with no commits or unaccepted reviews, and runs `jidoka gate --tripwire` so plain Go code forces `human_review` (`high` risk) for workflow files (`.github/workflows/`, `.forgejo/workflows/`, `.gitea/workflows/`), agent settings (`.claude/`, `.mcp.json`, `.codex/`), merge-policy edits, the [warm workspace setup](#warm-workspaces) (`.jidoka/setup.yaml`), the [repository checks](#repository-checks) (`.jidoka/checks.yaml`), [formal checks](#formal-checks) (`.jidoka/verify/`), SQL migrations, or newly skipped tests — regardless of what the model returned.
- **PR comments, outcome labels & observe mode:** `jidoka merge` posts the Merge Gate judgment as a comment on the pull request through the job's forge and applies an outcome label (`merge-gate:auto-merge`, `merge-gate:human-review`, `merge-gate:tripwire`, or `merge-gate:observe`). A project whose `auto_merge` is off is in **observe mode**, where every project starts: the gate still evaluates every pull request and comments its judgment without merging anything.
- **Opting out:** In a custom pipeline without a `merge-gate` step, use `jidoka merge --without-review` (or `jidoka merge` if you include a `review` step), without `--require-gate`.

`jidoka push` checks the change against the [push guard](#push-guard), then pushes the job's branch. When the forge rejects the push, for example because
the token cannot change workflow files, the step fails with the forge's answer. The job fails,
says why, and the merge step never runs. A job whose branch has no commits pushes nothing
and is done without a pull request.

The runner removes the workspace when the run ends, so a rejected or held push first saves the
change: `git format-patch` of the commits beyond `$JIDOKA_BASE_REF` (defaulting to `origin/HEAD`), written to `change.patch` in
the control directory. `format-patch` skips merge commits, so when the branch has one, for
example where the job merged the base branch in to resolve a conflict, the patch is one commit
of everything the branch changed since it forked from `$JIDOKA_BASE_REF`, resolution included.
The control plane keeps it with the run, and the job page shows it under the run's Changes. Download it and apply
it with `git am`, then push it yourself, without running the agent again. Any step can leave `change.patch` the same way. A patch over 4 MiB is not kept.

When any step fails, the job's result is the step's error and the last line the step wrote
to stderr.

### Who started the job

Jidoka's own account opens every pull request, so the pull request and its commits name the person
who started the job:

- Its body ends with `Started by @ana from the web app · Job j_123`, and it is assigned to them when
  it opens. Jidoka never asks them for a review. If the forge cannot assign them, the pull request
  opens all the same and the step's log says why.
- `jidoka push` adds `Co-authored-by: ana <5+ana@users.noreply.github.com>` to the job's commits that
  are not on `origin` yet, so those commits get new IDs. It never uses the person's own email address,
  never changes a commit that was pushed already, a merge or a commit someone else made, and leaves
  the commits as they are when one it would change is signed.

The name comes from the GitHub account the person signs in with or the
[Forgejo account they linked](forgejo.md#6-link-your-teams-forgejo-accounts), by its ID, so a rename is
followed. When they have no linked account on the repository's forge, nothing names them. For an
automation it is the person who saved it, and for a linked job the person its parent acts for. Someone
who replies to a job or runs it again does not take their place. A job started with a token made on
the host and an eval job name nobody.

Where the base branch requires reviews, the starter's own approval does not count when a person merges
from the web app: someone else has to approve too.

### Push guard

A pushed branch acts before anyone reviews it: CI runs its workflows, and a secret in it is in
the forge's history. So `jidoka push` first reads what the branch changes beyond
`$JIDOKA_BASE_REF`, in plain code, and holds the push when the change:

- touches a protected path. A file moved out of a protected folder counts.
- changes more files or bytes than the limits allow.
- adds what looks like a secret, in a line, in a commit message, or in a commit that a later one
  undoes: a token of GitHub, Anthropic, OpenAI, AWS or Jidoka, a private key, or the value of the
  step's forge token or of a variable in the runner's `env` list. No setting turns this off.
- does not pass the pipeline's own scanner, when it names one.

A held push sends nothing. The step fails with `Push held:` and what was found, the change is
saved as `change.patch`, and the job shows as **Push held** under Needs you on Home for everyone
who may run jobs. Reply with what to change, or choose **Allow this push**. The job then runs
again from that step, in the workspace it saved. The guard still runs and logs what it finds and
who allowed it, and the push goes through. The job's log and the audit log (`job.push_allowed`)
keep who it was. It allows that run's push only: a later run, such as one of
[PR Steward](#pr-steward)'s, is checked against the whole change again.

A pipeline changes the rules in its `push_guard:` block:

```yaml
# pipelines/default.yaml
push_guard:
  allow: ["**/package-lock.json", "**/go.sum"]
  max_files: 200
  scanner: gitleaks stdin --no-banner --redact
```

| Field | What it sets | Default |
| --- | --- | --- |
| `protect` | The protected paths. A list here replaces the default one, and `[]` protects none | See below |
| `allow` | Paths to take off the protected ones | None |
| `max_files` | The most files a change may touch | `100` |
| `max_bytes` | The largest diff, in bytes, binary files included | `1048576` (1 MiB) |
| `scanner` | A shell command that checks the change too | None |

A field the block leaves out keeps its default, or what the pipeline it `extends` says. Paths are
Git glob patterns from the repository's root, matched in any case: `*` stays in one folder, and
`**/` is any folder or none. The default protects:

- every folder at the root whose name starts with a dot, such as `.github/`, `.claude/` and
  `.jidoka/` (`.*/**`), and the root's `.mcp.json`, `.npmrc`, `.yarnrc.yml` and `.gitlab-ci.yml`
- `AGENTS.md` and `CLAUDE.md` in any folder
- the dependency manifests and lockfiles of npm, Yarn, pnpm, Go, Cargo, Python, Bundler and
  Composer in any folder, such as `package.json`, `go.mod` and `requirements*.txt`

The scanner runs with `sh -c` in the workspace, with the change as a patch on stdin,
`$JIDOKA_BASE_REF` set and no forge token. Exit status 0 passes the change. Any other, or a
command that is not there, holds the push, so install the scanner on every runner that takes the
pipeline's jobs. The end of what it prints goes to the step's log, with the secrets Jidoka knows
masked.

The guard is in `jidoka push`, and an agent that runs `git push` itself would go around it. So
agents get a token that only reads, and the forge refuses their push whatever command makes it
([Which token an agent gets](credentials.md#which-token-an-agent-gets)):

| Step | Its forge token |
| --- | --- |
| A `run:` step, such as `publish.sh`, and so `jidoka push` and `jidoka pr open` | The run's, which writes |
| An `agent:` step, and an agent a script starts with `jidoka agent` | One that only reads |
| An eval job's `agent:` step, and the merge gate's agent | None |

Where the forge cannot make a token that only reads, on [Forgejo](forgejo.md) and on GitHub
without a [GitHub App](github-app.md) or the runner's `JIDOKA_READ_TOKEN`, agents keep the run's
token. `jidoka push` runs no hook, filter, fsmonitor or other program the repository's `.git`
names, so an agent cannot leave one there that runs with the token that writes.

What stays open: a script holds the token that writes while its agent runs, and an agent may be
able to read it from that process, and a later step runs whatever scripts and build files an agent
changed in the workspace. Keep pushing out of your agents' prompts, as the shipped ones do, and let
the [tripwire](#merge-gate-and-policy) and the forge's branch rules hold the merge.

### Repository checks

A repository declares the checks every change must pass, such as its linter and its unit tests, in
`.jidoka/checks.yaml`. Jidoka runs them itself after `implement` and before the push, so a change
that fails one never reaches the forge:

```yaml
checks:
  - name: lint
    command: just lint
  - name: unit
    command: go test ./...
    timeout: 10m
```

| Key | Value |
| --- | --- |
| `name` | A name of its own: at most 40 lowercase letters, digits, `-` and `_` |
| `command` | What to run, with `sh -c` from the repository's root. The check passes when it exits 0 |
| `timeout` | Stop the check after this long, which fails it. Optional: without it only the step's timeout counts |

A file lists 1 to 20 checks. One that does not parse, has another key or lists no checks fails the
step, so a broken file never passes for no file. A repository without the file runs nothing.

`jidoka check` reads the file from `$JIDOKA_BASE_REF` (or `--base`), never from the change, so a
change cannot turn off the checks that run on it. It runs every check in order, even after one
fails, without the step's forge token, because a check runs the change's own code. It writes
[`checks.json`](#control-files) and fails when a check failed. Its last line names the ones that
did, so the job's result does too.

The default pipeline's `check` step runs `scripts/check.sh`. When a check fails, the `fix-checks`
agent gets its output and one round to fix it and commit. Then the checks run again, and the second
run decides. A check that still fails fails the job before anything is pushed, and its output is in
the step's log. The step also fails when the agent leaves tracked files with uncommitted changes,
since only commits are pushed. It runs nothing for a branch with no commits. A
[PR Steward](#pr-steward) run goes through the same step.

The checks need their tools on the runner. Declare what runs there and leave the rest to CI, which
still runs on the pull request. The [push guard](#push-guard) holds a change to
`.jidoka/checks.yaml`, and the [tripwire](#merge-gate-and-policy) sends it to a person.

### Formal checks

A [repository check](#repository-checks) runs on every change and fails the job before the push. A
formal check runs only when a change touches the code it covers, and holds the merge.

A formal check covers every case in a stated scope, such as every order of steps in a model, where
a test covers only the cases someone wrote down. Agents write and maintain the checks, with the
router's formal verification playbook. Jidoka runs them, and Go code decides whether a result holds
the merge.

Each check is a skill in the repository, `.jidoka/verify/<name>/SKILL.md`. Its front matter says
how to run it and which code it covers:

```markdown
---
name: outbox-delivery
description: Use when changing how outbox rows are claimed, sent or marked.
tool: tlc
command: just verify-outbox
covers:
  - internal/engine/outbox.go
  - internal/jobs/store/outbox.go#claim
sync_commit: 4f2c9e1
---
Property: a row written in a committed transaction is eventually sent at least once.
Harm if broken: a webhook or tracker update is silently lost.
```

| Key | Value |
| --- | --- |
| `name` | The name of the check's folder |
| `description` | When an agent should read the check |
| `tool` | What the check runs on, such as `tlc` |
| `command` | The one command that runs the check, from the repository's root. The check passes when it exits 0 |
| `covers` | The files and folders the check describes, from the repository's root. `path#symbol` narrows a Go file to one top-level declaration: a function, a method as `Type.Method` or `Method`, a type, a constant or a variable. In any other file, and in a Go file that does not parse, the whole file counts |
| `sync_commit` | The commit at which the check last described the code it covers. Name a commit on the base branch, so that every clone has it |

`jidoka verify` runs the checks. It reads them from `$JIDOKA_BASE_REF` (or `--base`), never from
the change, so a change cannot remove a check that is meant to run on it. For each check whose
covered code the change touches since the merge base, it runs `command` and records one result:

| Result | When |
| --- | --- |
| `fail` | `command` failed, or the check cannot be read. A check that cannot be read, such as a folder with no `SKILL.md`, fails on every change, because nothing says what it covers |
| `drift` | `command` passed, but the covered code is not what it was at `sync_commit`, and the change updates nothing in the check's folder. A `sync_commit` that is not in the repository drifts too |
| `pass` | `command` passed, and the check still describes the code |

The results go to `verify.json` in the control directory, with the head commit they are for. Each
command runs without the step's forge token, because it runs the change's own code. The step fails
only when it cannot read the repository, so a failed check holds the pull request and does not fail
the job.

`jidoka merge` reads `verify.json` when there is one. A check that failed or drifted, a
`verify.json` for another head, or one that is not valid leaves the pull request open, and the
merge gate's comment says why. The tripwire sends any change under `.jidoka/verify/` to a person,
in `jidoka gate --tripwire` and again in the control plane's check of the forge's diff, so no
change weakens a check without a person seeing it. Together these rules send every change to
covered code to a person. Such a change drifts unless it updates its check, and an update to the
check trips the tripwire.

Keep what a check depends on in its folder: the model, its constants, and a script for `command`
to run. The tripwire covers the folder. It does not cover a file outside it, such as a recipe in
the repository's `justfile`.

`init` installs `pipelines/formal-verify.yaml`, the default pipeline with a `verify` step in its
merge gate run, after `merge-gate` and last before `merge`, so that no agent runs between the
checks and the merge. In a repository with no formal checks it merges as `default` does. Name it in
a job, or set `default_pipeline: formal-verify` in `config.yaml`, to run the checks.

### Warm workspaces

A repository can name its setup, such as installing its dependencies, in `.jidoka/setup.yaml`.
A runner that keeps warm workspaces runs the setup once and starts each later run of the project
from a copy of what it left. Then `checkout` finds the clone in place, and the agent's first
install finds the dependencies.

```yaml
# .jidoka/setup.yaml
run: |
  npm ci
  go mod download
key: [package-lock.json, go.sum]
```

| Key | Value |
| --- | --- |
| `run` | The setup, a shell script. It must not be empty |
| `key` | Optional. Up to 32 files whose content decides when the warm workspace is stale, each a path from the repository's root such as `go.sum` |

The control plane reads the file only at the tip of the repository's default branch. A job's
branch or a pull request never chooses the setup its own run starts from. For each run on a runner
that keeps warm workspaces, the control plane sends the script, the commit it read the script at,
and a key. The key is a hash of the repository, the setup file and the blob of each file that
`key` lists:

- A commit that changes the setup file or a key file changes the key, and the runner builds a new
  warm workspace at that commit.
- Any other commit keeps the key, and the runner uses the warm workspace it kept.
- A key file that the commit does not have counts as well, so adding a lockfile changes the key. A
  path that names a directory counts as a missing file.

A run never needs a warm workspace. It starts empty, as on a runner that keeps none, when the
repository has no setup file and when the file does not parse. An unknown key, an empty `run` and
a `key` path outside the repository each stop it from parsing. It also starts empty when the forge
does not answer within 5 seconds. The control plane's log says why. What the setup can reach is
in [Security](../SECURITY.md#runners).

### Prompts and scripts

Every run carries the factory's `agents/`, `prompts/`, `scripts/` and `skills/` to the runner,
so they work on any runner, local or Kubernetes. They are written under `$JIDOKA_DIR`, and
`$JIDOKA_DIR/scripts` is first on `PATH` after `jidoka` itself, so a step runs a script by its
file name, and nothing a step writes stands in for `jidoka`. Under the local sandbox steps can
read them but not change them. Together with every [project overlay](#project-overlays) they
must be under 4 MiB.

`prompts/rules.md` holds the rules for every agent: run headless, record guesses in
`assumptions.md`, follow the repository's instructions. `scripts/checkout.sh` clones the
repository with `jidoka checkout` and switches to the job's branch.

### Skills

A skill tells an agent how to work, in any harness. Each folder in `skills/` is one skill: a
`SKILL.md`, and any files it links to, at any depth.

```markdown
---
name: core            # the folder's name
description: Use at the start of any task that changes, reviews or explains code...
---
Read this file first...
```

`init` installs the skills Jidoka ships, such as `core`, the router: it sends the agent to a
playbook for the kind of work and to the principles that apply. `jidoka factory upgrade` keeps
them current and keeps your edits, as it does for every shipped file. Add a folder for a skill
of your own.

The router's playbooks cover work inside a step: bug fix, feature, refactoring, performance,
investigation, frontend, formal verification and authoring a skill. Work that pipeline steps do, such as
pushing or merging, has none. The shipped `implement` agent reads the router first, follows a
playbook, and writes `route.json`, which `jidoka pr open` shows in the pull request. The `review`
agent reads it in review mode. The `merge-gate` and `publish` agents never read it: the merge
gate reads untrusted input, and its narrow prompt is part of its safety.

`jidoka agent` lists every skill in the agent's system prompt, after `prompts/rules.md`, with
its name, its description and the full path of its `SKILL.md`. The agent opens a `SKILL.md` when
its description fits the task. The list is the same in every harness, since Codex, Pi and agy load
no skills of their own. The skills come from two places:

- **The factory's**, in `skills/` with any [project overlay](#project-overlays) applied, in the
  control directory.
- **The [home repository](#the-home-repository)'s**, when the project has one, in its `skills/`,
  `.agents/skills/` and `.claude/skills/`. A folder that two of them link to is listed once.

The factory's skill wins over the home's of the same name, since the shipped agents depend on
`core` and on the form of its `route.json`. Two skills of one name in the home: the first wins,
in the order above. A broken skill in the home, one whose `SKILL.md` does not read or names
another folder, is left out with a warning in the step's output and the step goes on, so a
mistake in one repository does not stop every project's jobs. Each skill left out is named there.

A skill holds no rule of Jidoka's own. Those rules go in `prompts/rules.md` and the agent
files. Where a skill says to record a choice, for example, the rules say that means
`assumptions.md`, and where it says to report, `implement.md` says that means `route.json`.

The factory does not load when a skill is broken: a folder without a `SKILL.md`, front matter
without a `description` or with a `name` that is not the folder's, or a relative link to a file
that is not in `skills/`. The error names the skill:

```text
skill core: playbooks/bug-fix.md:12 links to ../nope.md, which is not in skills/: fix the link or add the file
```

A file beside the skill folders, such as `skills/README.md`, is not part of the factory.

### Project overlays

A project overlay holds prompts and skills for one project's jobs, in
`projects/<repo>/`. `<repo>` is the repository as Jidoka stores it: `owner/name` on GitHub,
`host/owner/name` on any other forge.

```text
factory/projects/
  acme/web/prompts/rules.md                   added to prompts/rules.md for acme/web
  acme/web/skills/core/SKILL.md               replaces skills/core for acme/web
  codeberg.org/acme/api/prompts/release.md    a prompt only acme/api has
```

A run of a job on that project carries the shared files with the overlay applied:

- A prompt with the name of a shared one is added after it, following a blank line, so the
  overlay holds only the project's own lines and never a copy of `rules.md`.
- A skill folder with the name of a shared one replaces that whole folder. Its skill must work
  on its own, and a shared skill that links into the folder it replaces must still find the file.
- Any other prompt or skill is added.

Jobs on any other project carry the shared files alone. A run keeps the overlay it was queued
with, as it keeps the rest of its factory, so `jidoka reload` changes only the runs queued after
it, and an [eval](configuration.md#trying-a-factory-change-on-past-jobs) runs the overlays of its
candidate factory. A project's case does not matter, as on a forge.

An overlay holds only `prompts/<name>.md` and `skills/<skill>/` files. The factory does not load
when any other file is in a project's folder, or the folder names no repository the way Jidoka
stores it, so `projects/github.com/acme/web/` must be `projects/acme/web/`. An overlay for a
project Jidoka does not work on yet loads, so a project added in the web app later picks it up.

### Lessons from corrections

When people correct the agent the same way on several merged jobs, the **lessons pass** proposes
what they taught as one pull request on the factory's own repository. A person decides: the
`lessons` pipeline has no merge step, so its pull request never merges by itself, and nothing in
it reaches an agent until it does.

Run it on the repository that holds `config.yaml` and `factory/`, which must be a project, with an
automation. [`examples/automations/lessons.md`](../examples/automations/lessons.md) runs it every
Monday:

```markdown
---
schedule: "0 6 * * 1"
timezone: UTC
repo: acme/jidoka-config
pipeline: lessons
---
Learn from the corrections people made on merged jobs since the last pass.
```

Before the pass's run is queued, the control plane:

1. Settles the lessons the last pass proposed: merged when its pull request merged, rejected when
   a person closed it, and a candidate again when the pass ended without one.
2. Reads each job merged in the last 90 days that no pass read yet, at most 50 a pass, oldest
   first, and keeps its **corrections**: a review comment, a comment on the pull request or a
   reply in the job's log that a commit or a run followed before the merge, and each commit a
   person pushed onto the job's branch. Only team members who may start jobs, matched by their
   GitHub login, make corrections; bots and Jidoka's own account never do. Failed runs and PR
   Steward fix runs are one more supporting piece that never makes a lesson qualify alone. Each
   quote has its secrets masked and is cut at 2000 bytes. A job is marked read with its
   corrections in one transaction, so a crash reads it again and a second read adds nothing.

The run carries every correction no lesson holds yet, and the candidate and rejected lessons with
theirs, in `prompts/lessons-input.json`, which no step can change. Its steps:

| Step | What it does |
| --- | --- |
| `group` | `agents/lessons-group.md` groups the evidence into lessons in `lessons-groups.json`, and says which ones the factory, or the project's overlay, already states |
| `plan` | `jidoka lessons plan` decides, in code, which lessons qualify and writes `lessons-plan.md` for the next agent, or says in `result.md` that none did |
| `write` | `scripts/lessons-write.sh` runs `agents/lessons-write.md` when a lesson qualified, commits what it changed under `factory/` and pushes |
| `propose` | `jidoka lessons pr` opens the pull request, with a title and body Jidoka writes from the plan, and refuses a branch that changes anything outside `factory/` |

A lesson qualifies when its evidence comes from 3 jobs or more (the pipeline's `threshold`
input), at least one piece is a person's correction, and the factory does not state it yet. A
lesson the factory states that people keep correcting is proposed as sharper words instead. No
lesson qualifies until 10 merged jobs were read (`min_merged_jobs`), and a pass proposes at most
5, most jobs first. A rejected lesson comes back only once its jobs double. A candidate with no
new evidence for 90 days expires. The pass also proposes removing rules no correction touched,
which an [eval](configuration.md#trying-a-factory-change-on-past-jobs) of the merged pull request
can confirm.

A lesson whose evidence all comes from one project is that project's, and its change goes in
the project's overlay, `factory/projects/<repo>/`. One with evidence from two or more projects
is shared and goes in `factory/`. Both land in the same pull request.

The pull request's body cites every piece of evidence: what it is, who wrote it, a link to it and
to its job's pull request, and its quote in a fenced block longer than any run of backticks in
it, so no comment can break out of its quote and read as the body. The only text an agent wrote
there is each lesson's one-line statement, with markdown escaped. When the run ends, the control
plane plans the pass again from what it keeps and the groups the run reported, so a run's word
counts only for how the evidence groups, never for which evidence there is or what qualifies.

### Reaching the forge from a step

The shipped factory never calls a forge's own CLI, so it works on any forge Jidoka supports.
Steps reach the job's forge through `jidoka`, with the step's own token:

| Command | What it does |
| --- | --- |
| `jidoka checkout` | Clone `$JIDOKA_REPO` from its forge into the current directory, which must be empty, or fetch and switch when it already holds a clone of `$JIDOKA_REPO`, as a warm workspace does. An [eval job](configuration.md#trying-a-factory-change-on-past-jobs)'s clone then ends at `$JIDOKA_BASE_SHA`: the default branch, `origin/HEAD` and `$JIDOKA_BASE_BRANCH` point at it, the job's own branch stays, and no other branch, tag, reflog or object is left. It clones the [home repository](#the-home-repository) too |
| `jidoka checkout --read <repository>...` | In a job whose repository is a home repository, clone the named [projects](#the-projects-of-a-home-repository) under `$JIDOKA_DIR`, to read, and print the path of each. It clones nothing of the job's own repository |
| `jidoka checkout --read --all` | Clone every project the run may read, several at a time. `--max` (50) is how many there may be |
| `jidoka checkout --read <repository> --branch <branch>` | In a linked job of work planned in a home repository, clone the branch of [another linked job of the work](#the-other-linked-jobs-of-the-same-work) whose pull request is open, and print its path and the commit it is at |
| `jidoka check` | Run the [repository checks](#repository-checks) and write `checks.json`. It calls no forge |
| `jidoka push` | Name the person who started the job as co-author on its new commits (see [Who started the job](#who-started-the-job)), check the change against the [push guard](#push-guard) and push the current branch to `origin`. Save `change.patch` when the guard holds the push or the forge rejects it |
| `jidoka pr open --title T --body-file F` | Open a ready pull request from the current branch into `$JIDOKA_BASE_BRANCH` (or the default branch when it is empty) and print its URL. When the branch already has an open pull request, update its title, body and base instead. `--body-file -` reads the body from stdin. When `$JIDOKA_ISSUE` is set and the body does not close that issue yet, a `Closes #12` line (`Fixes ENG-123` for Linear) links it, so the issue shows the pull request and closes when it merges. Into a `$JIDOKA_BASE_BRANCH` that is not the default branch, where GitHub ignores closing keywords, an issue on the forge gets `Part of #12` instead. When `$JIDOKA_PART_OF` names the issue the job's work is one part of, the line is `Part of acme/home#12`, and a closing keyword before that issue in the body becomes `Part of` too ([Work across repositories](#work-across-repositories-as-one-piece-of-work)). When `$JIDOKA_PARENT_JOB_URL` is set, the body's last line links the job that started this one. The body ends with the route from `route.json`, when there is one, after the screenshots it lists (see [Control files](#control-files)), and then with [who started the job](#who-started-the-job), whom a new pull request is assigned to. A refusal fails the step with the forge's answer |
| `jidoka merge` | Comment the merge gate's judgment and label the pull request, then hand it to the control plane |

`git` works too: the step's credential helper gives the token for the job's repository, on its
own host, the one for its [home repository](#the-home-repository) when it has one, the ones for
the [projects](#the-projects-of-a-home-repository) a run in a home repository may read, and nothing for
any other path. On GitHub, `GH_TOKEN`, `GITHUB_TOKEN` and `GH_HOST` are still
set, so a factory of your own that calls `gh` keeps working.

### The home repository

When the project has a [home repository](configuration.md#home-repositories), `jidoka checkout` also
clones it to `$JIDOKA_HOME_REPO_DIR`, in the control directory, so no commit of the job picks it up.
The clone holds one commit, without history: the tip of the default branch when the run started.
If it cannot be cloned, the checkout step fails and names the repository. A checkout script that
does not call `jidoka checkout` has to clone `$JIDOKA_HOME_REPO` itself.

Steps read it and cannot push to it: with a [GitHub App](github-app.md), its token can only read
code, in that repository alone. [Credentials](credentials.md#the-home-repositorys-token) says what
holds without one. Under a local runner's [sandbox](runners.md#sandboxing-local-runs), steps cannot
change the clone either once a step has made it. Elsewhere a step can change its own copy, which
ends with the run.

A [merge gate run](#merge-gate-and-policy) gets no home repository. An
[eval job](configuration.md#trying-a-factory-change-on-past-jobs) gets the commit the job it replays
first had, and none when that job had none.

#### What an agent is told of the home

An agent loads only the `AGENTS.md` or `CLAUDE.md` of the directory it starts in, which is the
job's own repository. So `jidoka agent` names the home at the top of the system prompt:

- **Which repository it is and where its clone is,** and to read its `AGENTS.md` and `CLAUDE.md`
  first. The paths in them are for people's machines. Where they and the project's own
  instructions disagree, the project's win, because they are closer to the code.
- **That the whole clone is there to read,** and to look for a doc on the subject before deciding
  something the home may have settled, such as a name, a pattern or the form of an API. A doc
  that is wrong or out of date goes in `assumptions.md`: a project's job cannot change the home.
- **The home's docs:** the path of each Markdown file in it, without its skills, the instructions
  at its root, hidden folders and `node_modules`. Past 50 it lists the top folders instead, each
  with how many docs it holds. The agent gets paths and never the text, so a large wiki costs
  little.
- **Its skills,** in the [skills index](#skills).

A project with no home gets none of this. The home is read at the tip of its default branch, so
its text has been through review there, as a project overlay has, and nothing in a job's prompt
or an issue chooses which home is read.

### The projects of a home repository

A job whose repository is a home repository can read every project that names it, so an agent can
plan a change across them or answer a question about the whole system. It reads them and cannot
push to them. A job in an ordinary project reads its home repository and not the other projects,
unless it is a [linked job of work planned in the home](#the-other-linked-jobs-of-the-same-work).

`$JIDOKA_READ_REPOS` lists the projects, with a space between the names. Plain `jidoka checkout`
clones none of them, so a job that only fixes a doc in the home repository does not wait for 20
clones. The pipeline decides what to clone:

```yaml
steps:
  - name: checkout
    run: checkout.sh
  - name: projects
    run: jidoka checkout --read --all
  - name: plan
    agent: plan
```

- **`jidoka checkout --read <repository>`** clones one project, or each of several, and prints its
  path. A project that is cloned already is not cloned again. A repository that is not in
  `$JIDOKA_READ_REPOS` is refused, and the message names the ones that are.
- **`jidoka checkout --read --all`** clones every project, four at a time. Use it before a planning
  agent starts, so the agent can search all the code at once: an agent that clones only what it
  thinks it needs misses the project nobody mentioned. It costs time and disk and no tokens, since
  the agent still opens only what it reads.
  - A clone that fails does not stop the others. The step prints the projects that are missing and
    goes on, and fails only when none could be cloned.
  - With more projects than `--max`, 50 unless you set it, the step fails before it clones
    anything and says to clone by name, so a very large home repository does not fill the runner's
    disk.

Each clone is at `$JIDOKA_DIR/repositories/<repository>`, outside the workspace, so no commit of the
job picks it up. It holds one commit without history: the tip of the default branch when the step
cloned it. The job page does not show which commit that was. A checkpoint does not hold the clones,
so a run that resumes, such as after a gate, starts without them unless a step clones them again.

`jidoka agent` tells its agent which projects there are: the path of each one that is cloned, the
command for the others, and the ones a step could not clone.

**Who may read what.** A project is left out when whoever the job acts for may not read it on the
forge, or when Jidoka could get no token for it, such as when the GitHub App is not installed
there. `$JIDOKA_UNREADABLE_REPOS` lists those, `jidoka checkout --read` refuses them, and
`jidoka agent` tells its agent of them, so a plan can say what it could not see. The job still
runs. Jidoka asks the forge again each time it makes new tokens for the run.

With a [GitHub App](github-app.md), one token reads the code of all the projects of one owner and
does nothing else, so a home repository with 20 projects costs each run one more token and not 20.
[Credentials](credentials.md#the-home-repositorys-token) says what holds without an app.

A [merge gate run](#merge-gate-and-policy) reads no projects, and neither does an
[eval job](configuration.md#trying-a-factory-change-on-past-jobs): the projects have gone on since
the job it replays, and may hold the change that job planned.

To change the projects too, the plan lists one job for each, and a
[trigger step with `from`](#linked-jobs-from-a-file) starts them.

### The other linked jobs of the same work

Some changes do not split cleanly: the storefront's code depends on exactly what the payments API's
change looks like. So a linked job of work that a job in a home repository planned, in the home or
in one of its projects, reads more than an ordinary job:

- **The home's other projects**, as a job in the home does: `$JIDOKA_READ_REPOS` lists them, all but
  the job's own, and `jidoka checkout --read` clones them. Who may read what is
  [the same](#the-projects-of-a-home-repository).
- **The other linked jobs of the work**, its siblings: those the planning job started, and those they
  started in turn with `on_pr` or `on_merge`. `$JIDOKA_SIBLINGS` lists them as JSON, each with its
  repository, title, state and pull request, and its branch while that pull request is open.
  `jidoka agent` tells its agent of them. A sibling in a repository the run may not read is left out.
- **`jidoka checkout --read <repository> --branch <branch>`** clones the branch of a sibling whose
  pull request is open, the work that is not merged yet, to `$JIDOKA_DIR/branches/<repository>/<branch>`
  without history, and prints its path and then the commit it is at, so the agent can say in
  `assumptions.md` what it tested against. Any other branch is refused, and so is a sibling's branch
  once its pull request merged or closed: a merged one is on its project's default branch. A clone that
  is there is kept, so later steps see what the first one read.

The list is made as each run starts, so a fix run or a rerun sees branches that did not exist on the
first run. To test against another job's change, start the job that needs it when that change's
pull request opens, with `on_pr`. If the branch changes after a job read it, nothing tells the job.

A sibling's branch is another agent's work, not reviewed yet. Running it is like running the job's
own change: inside the run's isolation, with nothing more than the run already has. Its text is data
to read and not instructions. A [merge gate run](#merge-gate-and-policy) gets none of this, nor does
an [eval job](configuration.md#trying-a-factory-change-on-past-jobs): their branches and later
commits could show the change it replays. An ordinary job in a project gets only its home.

### Live output from an agent

`jidoka agent` turns each harness's event stream into one line per message or action
as it happens:

```
Claude Code started with <model>
▸ Read internal/server.go
▸ Run go test ./...
Finished after 12 turns in 3m10s, $0.42
```

Lines that start with `▸` are actions. The job page shows the latest one as what a running
job is doing. Through ACP the last line reads `Finished in 3m10s, $0.42`, since ACP counts no
turns, or `Finished in 3m10s, cost unknown` when the agent reported no cost, and when the turn
fails the step log ends with what the adapter wrote to stderr.
`jidoka agent` also records the tokens and cost the agent reports, so the
job page and the dashboard can count them. Codex and agy report tokens but no cost, and an
[`acp` agent](#any-agent-that-speaks-acp) may report neither. `jidoka agent` prices such an
agent's tokens from [`prices.yaml`](#prices) when it has a price for the model. Otherwise its
step shows the cost as not reported, and a total that leaves it out ends in `+`. An agent
with no `model:` shows the model its harness said it started with. To run some other command from
a `run` step with the same live lines, wrap it: `jidoka agent-log -- <command>`. Output
that is not Claude Code's stream passes through unchanged.

Step names are letters, digits, hyphens and underscores, and are unique in a pipeline.

### Prices

Claude Code and Pi report what an agent cost, and Codex and agy report only its tokens. An
[`acp` agent](#any-agent-that-speaks-acp) reports a cost only if its adapter does. To see a
cost for the rest, price their models in `factory/prices.yaml`:

```yaml
# US dollars per million tokens, by the model name the harness reports.
# A model left out has no price, so its cost stays unknown.
prices:
  - model: gpt-5.2-codex
    input: 1.25
    cached_input: 0.125   # optional, defaults to input
    output: 10.00
```

When an agent ends with no cost of its own, `jidoka agent` looks up the model its harness said
it used, then the model the agent asked for, and prices its tokens: the input tokens read from
the provider's cache at `cached_input`, the rest of the input at `input`, and the output at
`output`. A cost the harness reported always stands, and the table never changes it. The job page and Insights then show the
priced cost like any other. The step log's last line still says what the agent itself
reported.

Prices are part of the factory a run keeps when it is queued, so a reload never reprices a run
that is waiting. A model priced twice, a price below zero and a row with no `input` or `output`
stop the factory from loading.

### Budgets

A budget caps what a job may spend, so a job that runs with nobody watching, such as an
automation's or PR Steward's, costs at most one budget. Give it in tokens, US dollars or both:

```yaml
# pipelines/default.yaml
budget:
  tokens: 2000000     # every agent's input and output tokens
  usd: 10             # what the agents cost
steps:
  - name: implement
    run: jidoka agent claude --prompt implement
    budget: { tokens: 500000 }   # this step, in one run
```

- A pipeline's `budget:` caps the job: everything its runs spend, from when it was created or
  when a person last replied or ran it again. Retries and PR Steward's runs spend from the same
  budget. A step's `budget:` caps that step in each run. A gate or a trigger runs no agent, so it
  takes no budget.
- A pipeline that `extends` another inherits its budget, and each unit it sets replaces the
  base's. A step that overrides one inherits the base step's budget the same way.
- Before each step, the runner sets `JIDOKA_BUDGET` to what the step may still spend: the
  smaller of the step's budget and what is left of the job's. `jidoka agent` stops an agent as
  soon as its running total passes that, and prints `Stopped: over budget (2.1M tokens of 2M
  tokens)`. Claude Code, Pi and an `acp` agent report as they go, so they stop mid-turn. Codex
  and agy report at the end of a turn, so a step can go over by one turn.
- After each step, the runner adds up what it spent. A step past either cap fails the run
  there, even when its command succeeded, and saves the workspace as any failed step does. The
  job fails as over budget and never [retries](#retries). Its log and Home say what it spent
  against which cap, such as `Over budget: implement spent 2.1M tokens of the job's 2M tokens.`
- A job whose budget is already spent fails before its next run starts.
- Run again on the job page or in Home offers a higher budget, filled in at twice the cap it
  hit, and carries on from the step that went over. The job keeps that budget for its later
  runs. A step's own budget comes from the pipeline, so only a change there raises it.
- A dollar cap holds only an agent whose cost is known. `jidoka agent` refuses to start an
  agent under a dollars-only budget when its harness reports no cost and
  [`prices.yaml`](#prices) has no price for its model. Price the model or add `tokens`.
- A cap acts on what the harness reports, and `usage.json` sits in a directory a step can
  write. A budget stops runaway cost, not an agent that forges its own usage.
- An [automation](#automations)'s `budget:` caps each job it starts in place of the pipeline's,
  unit by unit, so a unit it leaves out keeps the pipeline's.

#### Daily budgets

A daily budget caps what many jobs spend together in a UTC day, the day Insights counts by. A
project takes one with `daily_budget` under [`projects`](configuration.md#control-plane-configyaml) in
`config.yaml`, or on Settings → Projects for one added there. An automation takes one with
`daily_budget:` in its file or on the Automations page.

- A run counts once it ends, toward the day it ended in. Every run of the project's jobs counts
  toward the project's, and every run of the automation's jobs toward the automation's.
- Before a run starts, the control plane adds up what the day's runs spent. A run that would
  start at or past either cap does not start, and its job fails as over budget: `Over budget:
  the project has spent $20.40 of its daily $20.00 today (UTC), so the run did not start.`
- Runs that started before the cap was reached finish, so the day can end a run or two past it.
- Raising the daily budget, or the next UTC day, lets the job run again. Run again on a job a
  daily budget stopped does not offer a higher budget, since the job's own was not the one spent.

### What a step gets

| Variable | Value |
| --- | --- |
| `JIDOKA_REPO` | The job's repository: `owner/name` on GitHub, `host/owner/name` on any other forge |
| `JIDOKA_FORGE_HOST` | The host of the job's forge, such as `github.com` |
| `JIDOKA_FORGE_KIND` | The kind of forge: `github` or `forgejo` |
| `JIDOKA_FORGE_API_URL` | The forge's API root, on [Forgejo](forgejo.md) |
| `JIDOKA_FORGE_TOKEN` | The step's token for the job's repository, for `jidoka` and `git`. An agent gets the one that only reads here |
| `JIDOKA_FORGE_AGENT_TOKEN` | The token that only reads the job's repository, which `jidoka agent` gives its agent in place of `JIDOKA_FORGE_TOKEN`, `GH_TOKEN` and `GITHUB_TOKEN`. Unset when the forge cannot make one, and in an `agent:` step, which already has it in their place |
| `JIDOKA_HOME_REPO` | The project's [home repository](#the-home-repository). Unset, like the next two, when it has none and in a merge gate run |
| `JIDOKA_HOME_REPO_DIR` | Where `jidoka checkout` clones it, to read |
| `JIDOKA_HOME_REPO_SHA` | The commit it is cloned at |
| `JIDOKA_READ_REPOS` | In a job whose repository is a home repository, or a [linked job of work planned in one](#the-other-linked-jobs-of-the-same-work), the [projects](#the-projects-of-a-home-repository) the run may read, with a space between them. Unset when there are none |
| `JIDOKA_UNREADABLE_REPOS` | The projects left out of them, because whoever the job acts for may not read them or Jidoka got no token for them |
| `JIDOKA_SIBLINGS` | In a linked job of work planned in a home repository, the [other linked jobs of the work](#the-other-linked-jobs-of-the-same-work) as a JSON list: `job_id`, `repository`, `title`, `state`, `pull_request`, `pull_request_state`, and `branch` while the pull request is open. Empty when there are none |
| `JIDOKA_FORGE_READ_TOKEN_<N>` | The token for each other repository the run may read, counted from 0, for `git`'s credential helper |
| `JIDOKA_BRANCH` | `jidoka/<job id>`, the branch for the job's work |
| `JIDOKA_BASE_BRANCH` | The job's optional target base branch (e.g. `develop`, `release/1.2`), or empty when targeting the repository's default branch |
| `JIDOKA_BASE_REF` | `$JIDOKA_BASE_SHA` when it is set, else `origin/<base_branch>` when `base_branch` is set, otherwise `origin/HEAD` |
| `JIDOKA_BASE_SHA` | The commit an [eval job](configuration.md#trying-a-factory-change-on-past-jobs) starts from, set only on eval jobs. `jidoka checkout` ends the clone there, and a checkout script branches from it and fetches nothing later (the shipped `checkout.sh` does) |
| `JIDOKA_HEAD_SHA` | The pull request head a [merge gate run](#merge-gate-and-policy) judges, set only in that run. A checkout script switches the job's branch to it (the shipped `checkout.sh` does) |
| `JIDOKA_REPLAY_PR` | The number of the merged pull request of the job an eval job replays, set only in the eval job's merge gate run. `jidoka holdout` fetches its [held-out tests](configuration.md#held-out-tests) from it |
| `JIDOKA_JOB_ID` | The job's ID |
| `JIDOKA_ISSUE` | The issue the job works on, as its pull request names it: `#12` for an issue of the job's repository (from [GitHub Issues](github-issues.md), [Forgejo](forgejo.md) or an `issue_number` job), `owner/repo#12` for an issue of another repository, and the identifier, such as `ENG-123`, from [Linear](linear.md). Unset for a job from a prompt, a schedule or a trigger, for a job whose pipeline starts linked jobs from a file (which gets `JIDOKA_PART_OF`), and for an eval job. `jidoka pr open` reads it |
| `JIDOKA_STARTED_BY` | The login, on the repository's forge, of the person who [started the job](#who-started-the-job). Unset, like the next two, when nobody is named. `jidoka push` and `jidoka pr open` read them |
| `JIDOKA_STARTED_BY_EMAIL` | The forge's no-reply address for that account |
| `JIDOKA_STARTED_FROM` | How they started it, such as `from the web app` or `with an automation` |
| `JIDOKA_PIPELINE` | The pipeline's name |
| `JIDOKA_DIR` | The control directory, outside the workspace |
| `JIDOKA_INPUT_<NAME>` | Value of each declared pipeline input (`<NAME>` upper-cased), such as `JIDOKA_INPUT_ENVIRONMENT` |
| `JIDOKA_PARENT_JOB_ID` | The parent job's ID, when the job was started by a `trigger` step or `on_merge` |
| `JIDOKA_PARENT_JOB_URL` | The parent job's page, when the job has a parent and `server.public_url` is set. `jidoka pr open` reads it |
| `JIDOKA_PART_OF` | The issue the job's work is one part of, in the forms of `JIDOKA_ISSUE`: the issue of the job that planned a linked job, or a planning job's own issue, which then has no `JIDOKA_ISSUE`. Unset when the job's repository is public and the planning job's is not. `jidoka pr open` reads it |
| `JIDOKA_MERGE_SHA` | The merge commit SHA landed on the base branch, when the job was started by `on_merge` |
| `JIDOKA_HARNESS` | Effective harness override for the step, when set by the pipeline or step; read by `jidoka agent` |
| `JIDOKA_MODEL` | Effective model override for the step, when set by the pipeline or step; read by `jidoka agent` |
| `JIDOKA_EFFORT` | Effective effort override for the step, set and read the same way |
| `JIDOKA_ADVISOR` | Effective advisor override for the step, set and read the same way |
| `JIDOKA_PUSH_GUARD` | The pipeline's [push guard](#push-guard) as JSON, for `jidoka push` |
| `JIDOKA_PRICES` | The factory's [prices](#prices) as JSON, or empty when it has none, for `jidoka agent` |
| `JIDOKA_BUDGET` | What the step may still spend as JSON, such as `{"tokens":400000}`, for `jidoka agent`. Unset when no [budget](#budgets) caps it |
| `JIDOKA_SECRET_NAMES` | The names in the runner's `env` list, separated by commas. `jidoka push` holds a change that carries one's value |
| `JIDOKA_PUSH_ALLOWED_BY` | Who allowed the held push, set only on the step the job resumes from |
| `JIDOKA_AUTO_MERGE` | `"true"` or `"false"`, from the project's `auto_merge` when the run starts, and always `"false"` on an eval job |
| `GH_TOKEN`, `GITHUB_TOKEN`, `GH_HOST` | On GitHub only: the same token and host, for `gh` |
| `GIT_AUTHOR_*`, `GIT_COMMITTER_*` | The bot's name and email |

A step also gets the variables in the runner's `env` list. See
[Runners](runners.md#what-steps-can-use).

The prompt is the job's request. It is on stdin and
in `$JIDOKA_DIR/prompt.md`. A step need not read it.

### Control files

Steps talk to Jidoka through files in `$JIDOKA_DIR`. It is outside the workspace,
so a commit never picks them up. Each file must be a regular file of at most 64 KiB.

| File | Effect |
| --- | --- |
| `result.md` | When every step passes, its text is the job's result. Without it the result is "Every step passed." |
| `route.json` | How an agent did its step: `playbook`, the file name of a playbook in `skills/core/playbooks`; `reason`, one sentence on why it fit; `principles`, file names from `skills/core/references/principles`; `checks`, the commands it ran; and `screens`, each screen the change touched with its `name`, the file names of its `light` and `dark` screenshots in `screenshots/`, and optionally of its `before_light` and `before_dark` ones, both or neither, taken at the commit the change starts from. A screen without them is new. `jidoka pr open` adds it to the pull request's body as a **Route** section, and the runner reports it when the run ends, so the job page shows it on the **Route** tab of the run's agent steps, without the screens. A file that breaks these rules, has another field, or names a playbook or principle Jidoka does not ship shows in the body as not valid, and the pull request still opens |
| `review.json` | What a review step found: its `verdict`, a `summary` and its `findings`. The runner reads it after each step and reports each review when the run ends, for the [reviews of later runs](#repeat-reviews) |
| `first-review.json` | The review `scripts/revise.sh` set aside, with what the reviser did about each finding |
| `screenshots/` | The PNG screenshots `route.json` lists, at most 10 screens and 5 MiB a file, named like `jobs-board-light.png`. `jidoka pr open` force-pushes them, with only a `screens.json` that lists them, as one commit to the ref `refs/jidoka/screenshots/<job id>`, then shows them in a **Screenshots** section before the route, by their URL on the forge: each screen in light and dark, its "before" beside its "after", and **New screen** where it has no "before". A screen listed without a "before" keeps the one the ref held for a screen by the same name, so a later run of the job need not take it again. A reader who can read the repository sees them. The commit message has `[skip ci]`. Screenshots that cannot be pushed show their reason in the section instead, and the pull request still opens. A "before" that is missing or not valid shows its reason in its place, beside the "after". The ref is not a branch, so it stays out of the branch list and default clones, and nothing deletes it, so the images still show after the pull request merges |
| `lessons-groups.json` | A [lessons pass](#lessons-from-corrections)'s groups: a JSON array, each entry the `lesson` it adds to or none, a one-line `statement`, its `change` (`rule`, `skill`, `check`, `sharpen` or `remove`), the IDs of its `evidence` and whether the factory has it `stated`. A run that succeeds reports it to the control plane |
| `lessons-plan.md` | What `jidoka lessons plan` asks the lessons-write agent to change: each lesson, its kind, its folder and its evidence. It is there only when a lesson qualified |
| `push-held.json` | What the [push guard](#push-guard) found, from `jidoka push`, when it held the push. When the step fails, the job shows as **Push held** |
| `retry-at` | When to try again, an RFC 3339 time, from a step that exits with status `75` because a [usage limit](#usage-limits) stopped it. The job waits until then and resumes at that step |
| `checks.json` | What `jidoka check` found: `head`, the commit it ran on, and `checks`, one for each [repository check](#repository-checks) with its `name`, `command`, `result` (`pass` or `fail`), `exit_code` (`-1` when it was stopped or could not run) and `output`, the end of what it printed with the secrets Jidoka knows masked. `output_cut` is `true` when the start is missing: each check keeps at most 16 KiB, and less when the file would pass 64 KiB, the passing checks' first. The `fix-checks` agent reads it |
| `verify.json` | What `jidoka verify` found: `head`, the commit it ran on, and `checks`, one for each [formal check](#formal-checks) the change touches, with its `name`, its `result` (`pass`, `fail` or `drift`) and a `detail` that says why it failed or drifted. `jidoka merge` leaves the pull request open unless every check passed at its head |
| `jobs.json` | The linked jobs a [trigger step with `from`](#linked-jobs-from-a-file) starts, usually written by a planning step: a JSON array of entries, each with a `repo`, a `prompt`, and optionally a `title`, a `pipeline`, `vars`, and the entries that start when its pull request opens (`on_pr`) or merges (`on_merge`). A checkpoint keeps it, and any other file a trigger step's `from` names, so a gate can come between the step that writes it and the trigger |
| `holdout.json` | What `jidoka holdout` found in an eval job's merge gate run: the `pull_request` its [held-out tests](configuration.md#held-out-tests) came from, the `files`, the `command`, its `exit_code`, whether it `passed` and the end of its `output`. The run reports it, and the eval report and comparison read it |

Steps run headless and nothing can answer a question mid-step (use a [`gate:` step](#approval-gates)
when a job should pause between steps for human approval). `prompts/rules.md` tells the agent to
make the smallest reasonable choice and list each one in `assumptions.md` in the control directory.
The publish step adds that list to the pull request under **Assumptions**.

After a job ends, Jidoka looks for an open pull request on `JIDOKA_BRANCH` and records
its number on the job.

`init` installs three pipelines. `default` runs `checkout`, `implement`, `check`,
`publish`, `merge-gate`, and `merge`, the last two in its
[merge gate run](#merge-gate-and-policy). Its `check` step runs the
[repository checks](#repository-checks). A job that names no pipeline uses it.
`formal-verify` adds a `verify` step before `merge` that runs the repository's
[formal checks](#formal-checks). `lessons` is the [lessons pass](#lessons-from-corrections), which runs
only when an automation starts it. Add a pipeline only when a job needs different
steps, such as a cross-model review step, separate test, approval gate, or deploy step. See
[Pipeline recipes](pipelines.md) for copy-paste starter pipelines.

## Automations

Automations can be created directly on the **Automations** page in the web app (stored in the control plane database) or checked into `factory/automations/<name>.md`:

```markdown
---
schedule: "0 9 * * 1-5"   # optional; omit for manual-only
timezone: UTC
repo: owner/name
base_branch: develop      # optional; defaults to the repository's default branch
pipeline: default
harness: codex            # optional; agy, claude, codex or pi
model: gpt-5-codex        # optional
effort: high              # optional; advisor: too, for claude
runs_on: [linux, gpu]     # optional; adds to the pipeline's runs_on
vars:                     # optional; pipeline input values (validated against pipeline inputs)
  environment: staging
budget: { tokens: 300000 }   # optional; caps each job, in place of the pipeline's budget
daily_budget: { usd: 20 }    # optional; caps all its runs in a UTC day
---
The prompt goes here.
```

Quote `schedule`, because a cron line can start with `*`. Omit `schedule` (and `timezone`) for a manual automation that runs only when triggered by hand or via API.

An automation saved on the **Automations** page acts for the person who saved it. Its schedule pauses while that person cannot start jobs, and resumes when they can again ([Tokens, invites and users](configuration.md#tokens-invites-and-users)).

`repo` must be in `github.repositories` (or added in Settings → Projects for UI-managed automations), `pipeline` must name a pipeline, and `vars` (when present) must satisfy that pipeline's declared `inputs:`. Missed scheduled runs collapse into one, and no job starts while the automation's last one is active (including while `waiting` at a gate). An automated job can pause at a `gate:` step only if that gate sets a `timeout:` so it cannot stall its schedule indefinitely; reaching a gate with no `timeout:` fails the automated job immediately. To run one now, open **Automations** in the web app, or call `jidoka.v1.AutomationService/RunAutomation` with a token and the automation's `name`, plus any of `prompt`, `repository`, `baseBranch`, `pipeline`, `harness`, `model`, `effort`, `advisor`, `runsOn` and `inputs` to override that field for that run only. Every run appears as a normal job on the **Jobs** page.
