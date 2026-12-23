# Pipelines

A pipeline is a named list of shell steps in `factory/pipelines/<name>.yaml`. A job names one
pipeline, and every job of that pipeline runs the same steps in the same order. Add a pipeline
only when a job needs other steps than the [shipped ones](#shipped-pipelines). Examples are a
review by a second model, a separate test, an approval gate or a deploy.
[Pipeline recipes](recipes.md) has pipelines to copy.

## Write a pipeline

1. Create the file `factory/pipelines/<name>.yaml`.
2. Set `description` to one sentence about what a job on this pipeline does.
   The New job form shows it, with the steps, under the pipeline picker.
3. Under `steps:`, add one entry for each step, in the order in which they must run.
   Give each step a `name` and one of `run`, `agent`, `gate` or `trigger`.
4. Add the [pipeline settings](#pipeline-settings) that the jobs need, such as `timeout` or
   `runs_on`.
5. Run `jidoka factory check`, then `jidoka reload`.
   [Factory files](factory.md#check-the-factory) says what to do when the check fails.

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

`default_pipeline` in `config.yaml` picks the pipeline for a job that names none.

## Run the steps on another harness or model

Use `extends` to run the steps of another pipeline with another harness or model. You copy no
agent prompt and no script.

1. Create a pipeline file, and set `extends` to the name of the base pipeline.
2. Set `harness` and `model`. Set `effort` and [`advisor`](agents-and-skills.md#effort-and-advisor) the same
   way, if you need them.
3. Run `jidoka factory check`, then `jidoka reload`.

```yaml
# pipelines/neon.yaml
description: Default steps on Antigravity (Gemini 4 Neon).
extends: default
harness: agy
model: gemini-4-neon-high
```

To change one step only, set `harness`, `model`, `effort` or `advisor` on that step.
[Overrides](#overrides) says which value wins.

## Add steps to an inherited pipeline

1. In a pipeline that sets `extends`, add the new step under `steps:`.
2. Give the step `before: <step>` or `after: <step>`, with the name of a step of the base
   pipeline.
   Without either, the new step runs after the last step.
3. To change an inherited step, add a step with the same `name` and set only the fields to
   change. Do not give it `before:` or `after:`.

This pipeline adds a plan before `implement`, and a review and a revision after it:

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

This pipeline extends `neon` with a review and a revision by Claude Opus, using the shipped
`review.sh` and `revise.sh`. The merge reads only the review that its own
[merge gate run](merging.md#merge-gate) wrote. `merge_gate_run: final-review` starts
that run with a review of the head of the pull request:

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

[Extends](#extends) lists what a pipeline inherits and the placement rules.

## Add inputs to a pipeline

An input is a named string value that a job gives to every step. `repo` is always there, and a
pipeline can declare more.

1. Under `inputs:`, add an entry for each input, with a `description`.
2. If the input is optional, give it a `default`.
   An input with no `default` is required.
3. In the steps, read each input as `JIDOKA_INPUT_<NAME>`, such as `$JIDOKA_INPUT_ENVIRONMENT`.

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

[Pipeline inputs](#pipeline-inputs) has the rules, and says where each kind of job gets its
values.

## Retry a job after a failure

A job runs again by itself after five kinds of failure. Each kind has a default, so a pipeline
needs a `retry:` block only to change one.

1. Add a `retry:` block to the pipeline.
2. Under it, add each kind of failure to change, with its `retries` and its `backoff` or
   `max_wait`.

```yaml
# pipelines/default.yaml
retry:
  runner_lost:   { retries: 2, backoff: 10s }
  run_failed:    { retries: 1, backoff: 1m }
  checks_failed: { retries: 2 }
  review_requested: { retries: 2 }
  usage_limit:   { retries: 3, max_wait: 24h }
```

[Retries](#retries) lists the kinds, their defaults and the limits of each field.

## Pipeline settings

| Setting | Value | Default |
| --- | --- | --- |
| `description` | One sentence on what a job on this pipeline does. Required | none |
| `extends` | The name of a pipeline to inherit from. See [Extends](#extends) | none |
| `timeout` | The longest time that all steps of a run take together, such as `60m` | none |
| `queue_timeout` | How long a run can wait for a runner, a duration such as `4h`. It overrides `server.queue_timeout` in `config.yaml` | `server.queue_timeout`, else no limit |
| `runs_on` | The [labels](runners.md#target-hosts-with-labels) that a runner must have to take the jobs | any runner |
| `isolation` | The least isolation that a runner must give to take the jobs: `none`, `process`, `container`, `gvisor` or `microvm`, weakest first. Any other value fails the load. [Isolation](sandbox.md#isolation-levels) says which runner gives which level | any runner |
| `harness`, `model`, `effort`, `advisor` | The values for every agent in the pipeline. See [Overrides](#overrides) | the agent file |
| `inputs` | The [inputs](#pipeline-inputs) that a job supplies | `repo` only |
| `on_merge` | The pipelines to start when the pull request merges. See [Linked jobs](linked-jobs.md#triggers-and-on_merge) | none |
| `retry` | How the job retries after each kind of failure. See [Retries](#retries) | the defaults |
| `push_guard` | What `jidoka push` holds. See [Push guard](merging.md#push-guard) | the defaults |
| `merge_gate_run` | The step where the [merge gate run](merging.md#merge-gate) starts | none |
| `budget` | What a run can spend. See [Budgets](budgets.md) | no limit |
| `steps` | The list of steps | none |

## Step settings

| Setting | Value |
| --- | --- |
| `name` | Letters, digits, hyphens and underscores. Unique in the pipeline |
| `run` | Shell commands. Use `run: \|` for more than one line |
| `agent` | The name of a file in `agents/`. The step runs `jidoka agent <name>` |
| `gate` | A question that pauses the job for a person. See [Gates](gates.md) |
| `trigger` | A pipeline to start as a linked job. See [Linked jobs](linked-jobs.md) |
| `timeout` | The longest time that this step takes, such as `5m` |
| `idle_timeout` | How long the step can print nothing before Jidoka stops it. The default is 15 minutes |
| `harness`, `model`, `effort`, `advisor` | The values for an agent in this step. See [Overrides](#overrides) |
| `before`, `after` | Where a new step goes in an inherited pipeline. See [Extends](#extends) |
| `budget` | What this step can spend. See [Budgets](budgets.md) |

A step has exactly one of `run`, `agent`, `gate` or `trigger`. A `gate` or `trigger` step cannot
set `timeout`, `idle_timeout`, `harness`, `model`, `effort` or `advisor`. Put a gate's timeout
inside `gate:`.

## Extends

A pipeline with `extends` inherits its steps from its base pipeline. It also inherits `timeout`,
`queue_timeout`, `harness`, `model`, `effort`, `advisor`, `runs_on`, `isolation`, `inputs`,
`on_merge`, `retry`, `push_guard`, `merge_gate_run` and `budget`. It inherits `description` too,
if it sets none. You can chain `extends` across pipelines.

| To | Set on the child pipeline |
| --- | --- |
| Replace the inherited labels | `runs_on:` with the new labels |
| Match any runner | `runs_on: []` |
| Replace the inherited isolation, even with a weaker level | `isolation:` with the new level |
| Match any runner, whatever its isolation | `isolation: none` |
| Replace the inherited merge triggers | `on_merge:` with the new triggers |
| Clear the inherited merge triggers | `on_merge: []` |
| Add an input, or change the `description` or `default` of an inherited one | `inputs:` |
| Change one field of `retry` | that field only. Each field and kind that the child leaves out keeps the inherited value |

Rules for new steps:

- `before:` and `after:` are only for a pipeline that uses `extends`. A step can have one of them,
  not both.
- They are only for a new step, not for a step that changes an inherited step by name. They must
  name a step of the base pipeline.
- New steps with the same anchor go in the order in which the file lists them. In
  [`pipelines/feature.yaml`](#add-steps-to-an-inherited-pipeline), `review` and `revise` go
  directly after `implement`, in that order. Two steps with `before: implement` go directly before
  `implement`, in their order.
- A new step must have `run`, `agent`, `gate` or `trigger`. It goes at its `before:` or `after:`
  anchor, or at the end.

Rules for a step that has the name of an inherited step:

- A command step keeps its `run` or `agent` and its timeouts, unless the new step sets them.
- A gate merges `message`, `timeout`, `details` and `send_back_to` into the inherited gate. A
  `send_back_to` with no value brings the default back.
- A trigger with the same target pipeline merges `vars`. A trigger with another `pipeline`
  replaces them.
- An override of a trigger step with `from` replaces the whole trigger.

## Overrides

`harness`, `model`, `effort` and `advisor` can come from four places. The step wins over the
pipeline, and the pipeline wins over the front matter of `agents/<name>.md`.

| Place | Applies to |
| --- | --- |
| Step | That step only |
| Pipeline | Every agent in the pipeline, from an `agent: <name>` step or from a script such as `review.sh`, `revise.sh` or `publish.sh` |
| Job or automation | Every step, except the steps of the merge gate run |
| `agents/<name>.md` | That agent, when nothing above sets a value |

- The runner gives each step its values as `JIDOKA_HARNESS`, `JIDOKA_MODEL`, `JIDOKA_EFFORT` and
  `JIDOKA_ADVISOR`, and `jidoka agent` reads them.
- A new `harness` drops the inherited model, effort and advisor, and any `command:` in the agent
  file, unless the same place names them too. A value for one harness never goes to another.
- An effort or advisor that the harness of an agent does not take stops the factory from loading.
  A job or automation that asks for one is refused.
- The web app, the choice of a runner and the model metrics of the Dashboard use the `harness`
  and `model` that apply to each step. The web app also shows its `effort` and `advisor`.

## Pipeline inputs

| Rule | Detail |
| --- | --- |
| Name | Must match `^[a-z][a-z0-9_]*$`: lowercase letters, digits and underscores, starting with a letter. `repo` is reserved and cannot be in `inputs:` |
| Required input | An input with no `default:`. A request without a value that is not empty fails with `400 Bad Request` |
| Optional input | An input with a `default:`, even `default: ""`. A job that gives no value gets the default |
| Unknown input | A request that gives an input the pipeline does not declare fails with `400 Bad Request` |
| Value | Each default and each value must be valid UTF-8, with no NUL bytes, and at most `1024` bytes (`1 KiB`) |
| Environment | Each step gets each input as `JIDOKA_INPUT_<UPPER(NAME)>`. `environment` becomes `JIDOKA_INPUT_ENVIRONMENT`. The prefix keeps inputs apart from the other `JIDOKA_*` variables |
| `extends` | A child pipeline inherits the inputs of its base. It can add inputs and change the `description` or `default` of an inherited input |

Every input of the pipelines in `server.default_pipeline`, `linear.pipeline` and
`github_issues.pipeline` must be optional. [GitHub Issues](github-issues.md) and
[Linear](linear.md) cannot give a job custom `vars`.

| Job source | Where its inputs come from |
| --- | --- |
| Web app | The **New job** form shows one field for each input of the selected pipeline, with its default, and marks the required ones. The job page shows each input that is not empty |
| Run API and MCP | `inputs` on `JobService/CreateJob`, or `inputs` on the MCP tool `create_job`. The repository is a field of its own |
| File automation | An optional `vars:` map in the front matter of `factory/automations/*.md`. The control plane checks it at load and reload |
| Automation in the web app or the database | The `vars` that the automation stores. A run that starts from the web app or from `jidoka.v1.AutomationService/RunAutomation` can override them |
| Trigger | A `trigger:` step or `on_merge:` passes the parent's inputs that the child declares, and its own `vars:` |

## Retries

| Kind | The job retries when | Default |
| --- | --- | --- |
| `runner_lost` | its runner stopped heartbeating for 10 minutes, stopped the run by itself, or started again after a crash and [reported the run lost](runners.md#when-a-runner-is-lost) | `retries: 2`, `backoff: 10s` |
| `run_failed` | a step failed, or the run timed out | `retries: 0`, `backoff: 1m` |
| `checks_failed` | the checks of its pull request failed, or the branch conflicts with its base ([PR Steward](pr-steward.md)) | `retries:` `github.steward_retries`, `backoff: 0s` |
| `review_requested` | a review bot that `review_bots` lists asked for changes on its pull request ([Review comments and commands](pr-steward.md#review-comments)) | `retries: 2`, `backoff: 0s` |
| `usage_limit` | a harness hit its [usage limit](#usage-limits), such as the session or weekly limit of Claude Code | `retries: 3`, `max_wait: 24h` |

| Field | Value |
| --- | --- |
| `retries` | How many times the job runs again after its first try, from `0`, which never retries, to `5` |
| `backoff` | The wait before the first retry, from `0s` to `1h`. It doubles for each retry after that, up to an hour |
| `max_wait` | For `usage_limit` only: how far ahead a reset can be, from `1s` to `168h` |

A kind or a field that the `retry:` block leaves out keeps its default. With no `retry:` block, a
job whose runner keeps getting lost runs three times in all.

## Shipped pipelines

`jidoka init` installs four pipelines:

| Pipeline | Steps |
| --- | --- |
| `default` | `checkout`, `implement`, `check`, `publish`, `merge-gate` and `merge`. The last two run in its [merge gate run](merging.md#merge-gate). Its `check` step runs the [repository checks](merging.md#repository-checks). A job that names no pipeline uses it |
| `formal-verify` | Adds a `verify` step before `merge` that runs the [formal checks](merging.md#formal-checks) of the repository |
| `lessons` | The [lessons pass](lessons.md). It runs only when an automation starts it |
| `score` | `checkout` and `score`. It [scores a merged change](factory.md#score-merged-changes). It runs only when a pipeline names it under `on_merge` |

The factory carries these shipped files for the pipelines:

- `prompts/rules.md` holds the rules for every agent: run headless, record guesses in
  `assumptions.md`, and follow the instructions of the repository.
- `scripts/checkout.sh` clones the repository with `jidoka checkout` and switches to the branch of
  the job.

## How a run works

Each command step runs with `sh -e`, in one workspace on one runner. The workspace starts empty, so a
clone of the repository is a step like any other. The steps run in order. The first command that fails
ends its step and the job, and Jidoka skips the steps after it.

Each step is a new process, so steps hand work on through files in the workspace. The
[step reference](step-reference.md) lists the commands, the variables and the control files that a
step can use. Steps run at a lower CPU priority, so a busy run cannot starve the control plane.

A pipeline that merges runs its last steps as a [merge gate run](merging.md#merge-gate), in a
workspace of their own.

Steps run headless, and nothing can answer a question in the middle of a step. `prompts/rules.md`
tells the agent to make the smallest reasonable choice, and to list each choice in `assumptions.md`
in the control directory. To pause between steps for a person, use a [gate](gates.md).

After a job ends, Jidoka looks for an open pull request on `JIDOKA_BRANCH`, and records its number on
the job.

### Timeouts

A run has three timeouts:

- **`timeout`** counts the time that the run runs, not the time that it waits.
- **`idle_timeout`** stops a step that prints nothing for that long, 15 minutes unless the step sets
  one. The job fails and says why. An agent prints a line for each message and action, so only a tool
  call that takes that long stays quiet. Give such a step a longer `idle_timeout`.
- **`queue_timeout`** is how long the run can wait for a runner. With neither it nor
  `server.queue_timeout` set, a run that no online runner can take stays queued for good.

Each of these timeouts, and the `timeout` of a step or a gate, must be `1s` or more. The factory does
not load with a shorter one.

A step that hits a timeout gets SIGTERM and five seconds to exit cleanly, then Jidoka kills it.
Jidoka keeps the usage that a harness reported before then. A harness that reports its cost only when
it finishes, such as Claude Code, shows none.

When a queue timeout passes, Jidoka cancels the run and the job fails. The error names what no online
runner had, such as a label, a harness or the isolation. The job does not retry, because its run would
only wait again. The queue timeout holds for every run of a job, and a reload does not change it for a
run that is queued already.

### Loops

An agent in a loop keeps printing, so no timeout finds it early. While the step runs, the job page
shows a tool call that the agent keeps making with the same input and the same result:

- 3 failures in a row
- 10 successes in a row, because to read a file again or to poll is often fine

Other calls in between do not count, so a loop of several calls shows too. Jidoka stops nothing.

### How retries work

- A retry runs the failed run again. A run that resumed after an approved gate resumes there again,
  with the same time left, so nobody approves twice.
- The job stays `working` while it waits for a retry. It posts why and when the retry starts, such as
  `Lint failed. Retry 1 of 2 starts in 1m.` Nobody is notified until the last retry fails.
- A reply, rerun or gate approval from a person, and a PR Steward run, count lost runners and failed
  runs from zero again. A rerun, a reply or a pull request comment from a person counts the retries of
  PR Steward from zero too.
- A run retries as the factory that it was queued with says, so a reload changes only the runs queued
  after it. PR Steward reads the current factory and `github.steward_retries` each time it looks.

These runs never retry:

- A run whose push was [held](merging.md#push-guard). A person decides at once.
- A run that went over its [budget](budgets.md). The job goes to the inbox on Home, and a person runs
  it again with a higher budget.
- A run that the control plane refused: its pipeline is gone, its checkpoint cannot be read, or it has
  no token.
- A run whose agent reported `failed`.
- An automated job that reached a gate with no timeout.

### Usage limits

A Claude Code or Codex subscription can run out of its session or weekly allowance in the middle of a
job. Jidoka then keeps the work, waits until the limit resets, and resumes at the step that hit the
limit.

- **While it waits.** The job stays `working` and holds no runner. The job page says what it waits
  for, and nobody is notified. The next run starts a minute after the limit resets, at the step that
  hit it, with the run timeout that was left. When the harness names no time, Jidoka tries again 15
  minutes later.
- **A limit at checkout.** A limit at or before `checkout` saved no checkpoint, so the run that
  ended runs again, as a retry does.
- **The project cap.** A job that waits longer than an hour gives up its place under the
  `max_running_jobs` cap of its project. It takes a place again when its run starts.
- **Too many waits.** `retries` is how often a job waits for a usage limit, and `max_wait` is how far
  ahead a reset can be. Past either, the job fails, and its message says when the limit resets.
- **Other retries.** The retries of a failed run never start for a usage limit, because they would
  only hit it again. A reply from a person counts the waits from zero, but keeps the wait.

## Limits

- A pipeline has no branches, loops or parallel steps. To review and then fix, write the review
  step and then the fix step.
- The factory files that a run carries, with every
  [project overlay](agents-and-skills.md#add-a-project-overlay), must be under 4 MiB.
- Loop detection shows nothing for a harness whose stream holds no tool results. Examples are
  the stream of Pi, and the stream of Codex for a web search.
- A usage limit that needs a person to buy credits, or a spend cap, does not reset by itself. It
  fails the run as any failure does.
