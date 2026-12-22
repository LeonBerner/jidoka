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

## Pause a job for approval

A gate is a step that pauses a job until a person answers it. The person approves the gate, sends
the job back or denies the gate. Use one so that a person
can read a spec or a smoke test before the job goes on. The job holds no runner slot while it
waits.

1. Add a step with `gate:` and the question for the person.

   ```yaml
   - name: approve-production
     gate: Promote to production?
   ```

2. If the gate needs a timeout or details, use the full form.
   `details` names a file in `$JIDOKA_DIR` that an earlier step writes, such as a test report.

   ```yaml
   - name: approve-production
     gate:
       message: Promote to production?
       timeout: 24h
       details: smoke-test.md
   ```

3. If an automation starts jobs of this pipeline, set a `timeout`.
   An automated job that reaches a gate with no `timeout` fails at once. Then a scheduled job
   cannot block its schedule.

[Gate fields](#gate-fields) has the rules.

## Answer a gate

A waiting job shows under **Needs a person** on Jobs, as **Needs approval**.

1. Open the job page, and read the **Gate** panel.
   It shows the `message`, the `details` file, the change so far, and when the gate times out.
2. If the change needs more work, pick a line number and write a comment on that line.
   You can comment on as many lines as you want.
3. Press **Approve**, **Send back** or **Deny**, and add a reason if you want.

| Answer | What the job does |
| --- | --- |
| **Approve** | Queues a run that starts at the step after the gate |
| **Send back** | Queues a run that starts at an earlier step, on the change that you read. The agent gets your reason and your comments, and the job then reaches the gate again |
| **Deny** | Ends as cancelled |

To answer, you need the `run` scope: an `admin` or `member` user, or a `full` or `run` token. The
[Run API](run-api.md#decide-a-gate) and the [MCP tools](mcp.md#tools) give the same answers.
[Gate fields](#gate-fields) says which step a job goes back to.

## Start another pipeline

A trigger starts a linked job, a job of another pipeline that runs on its own. Use a `trigger:`
step to start it in the middle of a pipeline. Use `on_merge:` to start it when the pull request
of the job merges.

1. To start a linked job from a step, add a step with `trigger:`.
   The short form names only the pipeline. The full form also gives values for the inputs of the
   linked job, under `vars`.

   ```yaml
   - name: start-tests
     trigger: gpu-tests

   - name: start-deploy
     trigger:
       pipeline: deploy
       vars:
         environment: staging
   ```

2. To start a linked job when the pull request merges, add `on_merge:` at the top of the
   pipeline.

   ```yaml
   on_merge:
     pipeline: deploy
     vars:
       environment: staging
   ```

3. To start more than one pipeline on a merge, give `on_merge:` a list.

   ```yaml
   on_merge:
     - pipeline: deploy
       vars:
         environment: staging
     - pipeline: notify-release
   ```

4. To start a pipeline on only a share of merges, give its entry a `sample`.
   The value is a number from 0 to 1. This entry starts on about one merge in five.

   ```yaml
   on_merge:
     pipeline: audit
     sample: 0.2
   ```

[Triggers and `on_merge`](#triggers-and-on_merge) says what the linked job gets and when
`on_merge` fires.

## Start linked jobs from a file

A `trigger:` step can start the linked jobs that an earlier step wrote in a file. Use it for a plan
of a change across the [projects of a home repository](home-repository.md): one job in each
repository that the change touches. Each job has its own branch, pull request, checks and merge
gate.

1. Add a step, such as a planning agent, that writes the jobs to a file in `$JIDOKA_DIR`.
   The file is a JSON array with one entry for each job. See
   [Linked job entries](#linked-job-entries).

   ```json
   [
     {"repo": "acme/payments-api", "title": "Return the currency", "prompt": "Add `currency` to GET /prices..."},
     {"repo": "acme/storefront", "title": "Show the currency", "prompt": "...", "pipeline": "default"}
   ]
   ```

2. If a person must read the plan first, add a [gate](#pause-a-job-for-approval) after that step.
3. Add a `trigger:` step with `from` and the file name.

   ```yaml
   - name: start-work
     trigger:
       from: jobs.json        # a file in $JIDOKA_DIR
       pipelines: [default]   # what an entry may ask for; the first is the default
       max: 10                # more entries than this fail the step; 10 when unset
   ```

4. If one job can start only after another, put its entry under the other entry's `on_merge` or
   `on_pr`.
   An entry under `on_merge` starts when the pull request of its parent merges. An entry under
   `on_pr` starts when that pull request opens.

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

For example, the storefront can use a field only after the payments API has it. A plan that finds
nothing to change writes `[]`. The trigger step then starts nothing and passes.

## Take an issue to production

This example takes an issue to a pull request, merges it, and deploys the merged commit in stages
on deploy runners. `jidoka init` does not install these pipelines.

1. Copy [`examples/pipelines/agents/plan.md`](../examples/pipelines/agents/plan.md) to
   `factory/agents/plan.md`.
2. Add your deploy scripts, `deploy.sh` and `smoke-test.sh`, to `factory/scripts/`.
3. Add the two pipelines below to `factory/pipelines/`.
4. Give the runners that hold the deploy credentials the label `deploy`.
5. Run `jidoka factory check`, then `jidoka reload`.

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

A job goes through the two pipelines like this:

- **Plan and build.** A `feature` job can start from [GitHub Issues](github-issues.md),
  [Linear](linear.md), the web app, the Run API or MCP. It checks out the repository, and `plan`
  writes `$JIDOKA_DIR/plan.md`. `implement` then builds one commit for each piece of the plan.
- **Pull request.** `publish`, `merge-gate` and `merge` open the pull request, or merge it
  automatically. The pull request lists the pieces, so a person can review it one commit at a
  time. [Plan and build](recipes.md#plan-and-build) describes this recipe.
- **Deploy.** When the pull request merges, `on_merge` starts a linked `deploy` job, with
  `JIDOKA_PARENT_JOB_ID` and `JIDOKA_MERGE_SHA` set. Only a runner with the `deploy` label claims
  it.
- **Promote.** `deploy` checks out the exact merged commit, then deploys and smoke-tests
  `staging`. It writes `$JIDOKA_DIR/smoke.md` and pauses at `approve-production`. An approval
  deploys that exact commit to `production` and runs the production smoke tests.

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

## Wait out a usage limit from a step

`jidoka agent` waits out the usage limit of its harness by itself. Any other step can ask for the
same wait.

1. Write the time to try again, as an RFC 3339 time, to `$JIDOKA_DIR/retry-at`.
2. Exit with status `75`.
   The job waits until that time, then resumes at this step. Status `75` with no time, or with
   a time in the past, is a plain failure.

[Usage limits](#usage-limits) describes the wait.

## Show live output from a command

`jidoka agent` prints one line for each message and action of an agent. To get the same lines
from another command in a `run` step, wrap the command:

```sh
jidoka agent-log -- <command>
```

Output that is not the stream of Claude Code passes through unchanged.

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
| `on_merge` | The pipelines to start when the pull request merges. See [Triggers and `on_merge`](#triggers-and-on_merge) | none |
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
| `gate` | A question that pauses the job for a person. See [Gate fields](#gate-fields) |
| `trigger` | A pipeline to start as a linked job. See [Trigger fields](#trigger-fields) |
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

## Gate fields

| Field | Value |
| --- | --- |
| `message` | Required. A string that is not empty, valid UTF-8, with no NUL bytes and at most `1024` bytes. Jidoka trims it |
| `timeout` | Optional. A Go duration of `1s` or more, such as `24h` or `72h`. Without it, a job from the web app, the Run API, MCP, GitHub Issues or Linear waits until a person approves, denies or cancels it |
| `details` | Optional. One file name in `$JIDOKA_DIR` that matches `^[A-Za-z0-9][A-Za-z0-9_.-]*$`, with no `/`, no `..` and no symlink |
| `send_back_to` | Optional. The step that a job goes back to when a person sends it back. Without it, that is the last `agent:` step before the gate |

- The step in `send_back_to` must be a `run` or `agent` step after `checkout` and before the gate. It
  cannot be the first step of the pipeline.
- No trigger can come between that step and the gate, because the trigger would start its jobs
  again. The factory refuses a `send_back_to` that breaks one of these rules.
- If a gate has no `send_back_to` and no such `agent:` step before it, it takes only an approval or
  a denial.
- `gate` cannot go with `run`, `agent` or `trigger` in one step.
- Jidoka reads the `details` file as a regular file of up to `64 KiB`. If no step wrote it,
  `details` is empty. If it is not a regular file, or it is over `64 KiB`, the run fails.
- A gate cannot be the first or the last step of a pipeline.
- If the pipeline has a `checkout` step, every gate must come after it.
- The factory checks where the gates are after it applies `extends`.

## Trigger fields

| Field | Value |
| --- | --- |
| `pipeline` | The pipeline of the linked job. The short form `trigger: <pipeline>` sets only this |
| `vars` | Values for the inputs of that pipeline. They cannot set `repo` or an input that the pipeline does not declare |
| `from` | A file name in `$JIDOKA_DIR`, not a path. Each entry of the file starts one linked job |
| `pipelines` | With `from`: the pipelines that an entry can ask for. The first is the default |
| `max` | With `from`: the most entries the file can have. The default is 10 |

- `trigger` cannot go with `run`, `agent` or `gate` in one step.
- `from` cannot go with `pipeline` or `vars`, because each entry gives its own. `pipelines` and
  `max` need `from`.
- `on_merge:` takes the same `pipeline` and `vars`, as one mapping or as a list. Each entry can
  also have a `sample`, the share of merges that start the linked job, from 0 to 1. Without
  `sample`, every merge starts it.

## Linked job entries

The file that a `trigger:` step with `from` reads is a JSON array. Each entry has these fields:

| Field | Value |
| --- | --- |
| `repo` | Required. The repository of the job |
| `prompt` | Required. What the job must do |
| `title` | Optional. Without it, the title comes from the prompt |
| `pipeline` | Optional. One of the step's `pipelines`. The default is the first one |
| `vars` | Optional. Values for the inputs of that pipeline |
| `on_merge` | Optional. Entries that start when the pull request of this job merges |
| `on_pr` | Optional. Entries that start when the pull request of this job opens |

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

## Commands for steps

The shipped factory never calls the CLI of a forge, so it works on any forge that Jidoka
supports. Steps reach the forge of the job through `jidoka`, with the token of the step:

| Command | What it does |
| --- | --- |
| `jidoka checkout` | Clone `$JIDOKA_REPO` from its forge into the current directory, which must be empty. If the directory already holds a clone of `$JIDOKA_REPO`, as a warm workspace does, fetch and switch. In an [eval job](evals.md#try-a-factory-change-on-past-jobs), the clone then ends at `$JIDOKA_BASE_SHA`: the default branch, `origin/HEAD` and `$JIDOKA_BASE_BRANCH` point at it, the branch of the job stays, and no other branch, tag, reflog or object is left. It clones the [home repository](home-repository.md) too |
| `jidoka checkout --read <repository>...` | In a job whose repository is a home repository, clone the named [projects](home-repository.md#the-projects-of-a-home-repository) under `$JIDOKA_DIR`, to read, and print the path of each. It clones nothing of the repository of the job |
| `jidoka checkout --read --all` | Clone every project that the run can read, several at a time. `--max` (50) is how many there can be |
| `jidoka checkout --read <repository> --branch <branch>` | In a linked job of work that a home repository planned, clone the branch of [another linked job of the work](home-repository.md#the-other-linked-jobs-of-the-same-work) whose pull request is open. Print its path and the commit it is at |
| `jidoka check` | Run the [repository checks](merging.md#repository-checks) and write `checks.json`. It calls no forge |
| `jidoka push` | Name the [starter of the job](merging.md#who-started-the-job) as co-author on its new commits, check the change against the [push guard](merging.md#push-guard), and push the current branch to `origin`. If the branch moved during the run, [rebase the new commits and push once more](merging.md#pushes-and-failed-steps). Save `change.patch` when the guard holds the push or the forge rejects it |
| `jidoka pr open --title T --body-file F` | Open a ready pull request from the current branch into `$JIDOKA_BASE_BRANCH`, or into the default branch when that is empty, and print its URL. [Pull request body](#pull-request-body) says what it adds. If the branch already has an open pull request into that base, update its title and body. A pull request from the same branch into another base is left as it is, unless it is the one in `$JIDOKA_PR`. `--body-file -` reads the body from stdin. A refusal fails the step with the answer of the forge |
| `jidoka merge` | Comment the judgment of the merge gate and label the pull request, then give it to the control plane |

`git` works too. The credential helper of the step gives a token only for these repositories, on
their own host:

- the repository of the job
- its [home repository](home-repository.md), when it has one
- the [projects](home-repository.md#the-projects-of-a-home-repository) that a run in a home
  repository can read

It gives nothing for any other path. On GitHub, `GH_TOKEN`, `GITHUB_TOKEN` and `GH_HOST` are set,
so a factory of your own that calls `gh` keeps working.

## Pull request body

`jidoka pr open` adds these lines to the body that a step gives it:

- **Issue.** If `$JIDOKA_ISSUE` is set and the body does not close that issue yet, it adds a
  `Closes #12` line, or `Fixes ENG-123` for Linear. The issue then shows the pull request, and
  closes when it merges.
- **Other base branch.** GitHub ignores a closing keyword in a pull request into a
  `$JIDOKA_BASE_BRANCH` that is not the default branch. There, an issue on the forge gets
  `Part of #12` instead.
- **Part of a larger piece of work.** If `$JIDOKA_PART_OF` names an issue, the line is
  `Part of acme/home#12`. A closing keyword before that issue in the body becomes `Part of` too.
  See [Work across repositories](#work-across-repositories-as-one-piece-of-work).
- **Parent job.** If `$JIDOKA_PARENT_JOB_URL` is set, the last line of the body links the job that
  started this one.
- **Route.** The body ends with the route from `route.json`, if there is one, after the
  screenshots that it lists. See [Control files](#control-files).
- **Job.** Then comes a line that names the job and the
  [starter of the job](merging.md#who-started-the-job). If `$JIDOKA_JOB_URL` is set, the line links
  the job. A new pull request is assigned to the starter. The pull request of an eval job has no
  such line.

## What a step gets

| Variable | Value |
| --- | --- |
| `JIDOKA_REPO` | The repository of the job: `owner/name` on GitHub, `host/owner/name` on any other forge |
| `JIDOKA_FORGE_HOST` | The host of the forge of the job, such as `github.com` |
| `JIDOKA_FORGE_KIND` | The kind of forge: `github` or `forgejo` |
| `JIDOKA_FORGE_API_URL` | The API root of the forge, on [Forgejo](forgejo.md) |
| `JIDOKA_FORGE_TOKEN` | The token of the step for the repository of the job, for `jidoka` and `git`. An agent gets the token that only reads here |
| `JIDOKA_FORGE_AGENT_TOKEN` | The token that only reads the repository of the job. `jidoka agent` gives it to its agent in place of `JIDOKA_FORGE_TOKEN`, `GH_TOKEN` and `GITHUB_TOKEN`. Unset when the forge cannot make one, and in an `agent:` step, which already has it in their place |
| `JIDOKA_HOME_REPO` | The [home repository](home-repository.md) of the project. Unset, like the next two, when it has none, and in a merge gate run |
| `JIDOKA_HOME_REPO_DIR` | Where `jidoka checkout` clones it, to read |
| `JIDOKA_HOME_REPO_SHA` | The commit that it is cloned at |
| `JIDOKA_READ_REPOS` | The [projects](home-repository.md#the-projects-of-a-home-repository) that the run can read, with a space between them. Set in a job whose repository is a home repository, and in a [linked job of work that one planned](home-repository.md#the-other-linked-jobs-of-the-same-work). Unset when there are none |
| `JIDOKA_UNREADABLE_REPOS` | The projects that are left out of `JIDOKA_READ_REPOS`, because the person the job acts for cannot read them, or Jidoka got no token for them |
| `JIDOKA_SIBLINGS` | In a linked job of work that a home repository planned, the [other linked jobs of the work](home-repository.md#the-other-linked-jobs-of-the-same-work) as a JSON list: `job_id`, `repository`, `title`, `state`, `pull_request`, `pull_request_state`, and `branch` while the pull request is open. Empty when there are none |
| `JIDOKA_FORGE_READ_TOKEN_<N>` | The token for each other repository that the run can read, counted from 0, for the credential helper of `git` |
| `JIDOKA_BRANCH` | `jidoka/<job id>`, the branch for the work of the job |
| `JIDOKA_BASE_BRANCH` | The optional base branch of the job, such as `develop` or `release/1.2`. Empty when the job targets the default branch of the repository |
| `JIDOKA_BASE_REF` | `$JIDOKA_BASE_SHA` when it is set, else `origin/<base_branch>` when `base_branch` is set, else `origin/HEAD` |
| `JIDOKA_BASE_SHA` | The commit that an [eval job](evals.md#try-a-factory-change-on-past-jobs) starts from. Set only on eval jobs. `jidoka checkout` ends the clone there. A checkout script branches from it and fetches nothing later, as the shipped `checkout.sh` does |
| `JIDOKA_START_SHA` | The commit that the branch of a [forked job](run-api.md#fork-a-job) starts from. Set only on forked jobs. A checkout script makes the new branch there, as the shipped `checkout.sh` does. `JIDOKA_BASE_REF` stays the base branch, so the diff of the job shows only its own change |
| `JIDOKA_HEAD_SHA` | The head of the pull request that a [merge gate run](merging.md#merge-gate) judges. Set only in that run. A checkout script switches the branch of the job to it, as the shipped `checkout.sh` does |
| `JIDOKA_PR` | The number of the pull request that the job recorded. Not set while the job has none. `jidoka pr open` and `jidoka merge` keep to that pull request after a person changes its base |
| `JIDOKA_REPLAY_PR` | The number of the merged pull request of the job that an eval job replays. Set only in the merge gate run of the eval job. `jidoka holdout` fetches its [held-out tests](evals.md#held-out-tests) from it |
| `JIDOKA_JOB_ID` | The ID of the job |
| `JIDOKA_JOB_URL` | The page of the job, when `server.public_url` is set. Not set for an [eval job](evals.md). `jidoka pr open` reads it |
| `JIDOKA_ISSUE` | The issue that the job works on, as its pull request names it. See [Issue forms](#issue-forms). `jidoka pr open` reads it |
| `JIDOKA_STARTED_BY` | The login, on the forge of the repository, of the [starter of the job](merging.md#who-started-the-job). Unset, like the next two, when nobody is named. `jidoka push` and `jidoka pr open` read them |
| `JIDOKA_STARTED_BY_EMAIL` | The no-reply address of the forge for that account |
| `JIDOKA_STARTED_FROM` | How the starter started the job, such as `from the web app` or `with an automation` |
| `JIDOKA_PIPELINE` | The name of the pipeline |
| `JIDOKA_DIR` | The control directory, outside the workspace |
| `JIDOKA_INPUT_<NAME>` | The value of each declared input, with `<NAME>` in upper case, such as `JIDOKA_INPUT_ENVIRONMENT` |
| `JIDOKA_PARENT_JOB_ID` | The ID of the parent job, when a `trigger` step or `on_merge` started the job |
| `JIDOKA_PARENT_JOB_URL` | The page of the parent job, when the job has a parent and `server.public_url` is set. `jidoka pr open` reads it |
| `JIDOKA_PART_OF` | The issue that the work of the job is one part of, in the forms of `JIDOKA_ISSUE`. See [Issue forms](#issue-forms). `jidoka pr open` reads it |
| `JIDOKA_MERGE_SHA` | The merge commit on the base branch, when `on_merge` started the job |
| `JIDOKA_HARNESS` | The harness for the step, when the pipeline or the step sets one. `jidoka agent` reads it |
| `JIDOKA_MODEL` | The model for the step, when the pipeline or the step sets one. `jidoka agent` reads it |
| `JIDOKA_EFFORT` | The effort for the step, set and read the same way |
| `JIDOKA_ADVISOR` | The advisor for the step, set and read the same way |
| `JIDOKA_PUSH_GUARD` | The [push guard](merging.md#push-guard) of the pipeline as JSON, for `jidoka push` |
| `JIDOKA_PRICES` | The [prices](budgets.md#prices) of the factory as JSON, or empty when it has none, for `jidoka agent` |
| `JIDOKA_BUDGET` | What the step can still spend as JSON, such as `{"tokens":400000}`, for `jidoka agent`. Unset when no [budget](budgets.md) caps it |
| `JIDOKA_SECRET_NAMES` | The names in the `env` list of the runner, with a comma between them. `jidoka push` holds a change that carries the value of one |
| `JIDOKA_PUSH_ALLOWED_BY` | Who allowed the held push. Set only on the step that the job resumes from |
| `JIDOKA_AUTO_MERGE` | `"true"` or `"false"`, from the `auto_merge` of the project when the run starts. Always `"false"` on an eval job |
| `GH_TOKEN`, `GITHUB_TOKEN`, `GH_HOST` | On GitHub only: the same token and host, for `gh` |
| `GIT_AUTHOR_*`, `GIT_COMMITTER_*` | The name and email of the bot |

A step also gets the variables in the `env` list of the runner. See
[Runners](runners.md#what-a-local-step-gets).

The prompt is the request of the job. It is on stdin and in `$JIDOKA_DIR/prompt.md`. A step does
not have to read it.

### Issue forms

`JIDOKA_ISSUE` and `JIDOKA_PART_OF` name an issue in one of these forms:

| Form | Issue |
| --- | --- |
| `#12` | An issue of the repository of the job, from [GitHub Issues](github-issues.md), [Forgejo](forgejo.md) or a job with an `issue_number` |
| `owner/repo#12` | An issue of another repository |
| `ENG-123` | The identifier of an issue from [Linear](linear.md) |

`JIDOKA_ISSUE` is unset in these jobs:

- a job from a prompt, a schedule or a trigger
- a job whose pipeline starts linked jobs from a file, which gets `JIDOKA_PART_OF` in its place
- an eval job

`JIDOKA_PART_OF` is the issue of the job that planned a linked job. In a planning job, it is the
issue of that job, which then has no `JIDOKA_ISSUE`. It is unset when the repository of the job is
public and the repository of the planning job is not.

## Control files

Steps talk to Jidoka through files in `$JIDOKA_DIR`. The directory is outside the workspace, so a
commit never picks them up. Each file must be a regular file of at most 64 KiB.

| File | Effect |
| --- | --- |
| `result.md` | When every step passes, its text is the result of the job. Without it, the result is "Every step passed." |
| `assumptions.md` | The choices that the agent made with nobody to ask. The publish step adds the list to the pull request under **Assumptions** |
| `route.json` | How an agent did its step. See [Route](#route). `jidoka pr open` adds it to the body of the pull request as a **Route** section. The runner reports it when the run ends, and the job page shows it on the **Route** tab of the agent steps of the run, without the screens. A file that breaks the rules, has another field, or names a playbook or principle that Jidoka does not ship shows in the body as not valid. The pull request still opens |
| `review.json` | What a review step found: its `verdict`, a `summary` and its `findings`. The runner reads it after each step and reports each review when the run ends, for the [reviews of later runs](pr-steward.md#repeat-reviews) |
| `score.json` | How good a merged change is: a `score`, a whole number from 1 to 5, and a short `summary`. The control plane keeps it when `on_merge` started the job. The change that it scores, and that job, stay as they are. A file that is not valid gives no score, and the job goes on |
| `first-review.json` | The review that `scripts/revise.sh` set aside, with what the reviser did about each finding |
| `screenshots/` | The PNG screenshots that `route.json` lists, named like `jobs-board-light.png`. At most 10 screens, and 5 MiB a file. See [Screenshots](#screenshots) |
| `lessons-groups.json` | The groups of a [lessons pass](lessons.md): a JSON array. Each entry has the `lesson` it adds to, or none, a one-line `statement`, its `change` (`rule`, `skill`, `check`, `sharpen` or `remove`), the IDs of its `evidence`, and whether the factory has it `stated`. A run that succeeds reports it to the control plane |
| `lessons-plan.md` | What `jidoka lessons plan` asks the lessons-write agent to change: each lesson, its kind, its folder and its evidence. It is there only when a lesson qualified |
| `push-held.json` | What the [push guard](merging.md#push-guard) found, from `jidoka push`, when it held the push. When the step fails, the job shows as **Push held** |
| `retry-at` | When to try again, an RFC 3339 time, from a step that exits with status `75` because a [usage limit](#usage-limits) stopped it. The job waits until then and resumes at that step |
| `checks.json` | What `jidoka check` found. See [Checks file](#checks-file). The `fix-checks` agent reads it |
| `verify.json` | What `jidoka verify` found: `head`, the commit that it ran on, and `checks`. Each check is a [formal check](merging.md#formal-checks) that the change touches, with its `name`, its `result` (`pass`, `fail` or `drift`) and a `detail` that says why it failed or drifted. `jidoka merge` leaves the pull request open unless every check passed at its head |
| `jobs.json` | The linked jobs that a [trigger step with `from`](#start-linked-jobs-from-a-file) starts, usually from a planning step. Each entry is a [linked job entry](#linked-job-entries) |
| `holdout.json` | What `jidoka holdout` found in the merge gate run of an eval job: the `pull_request` that its [held-out tests](evals.md#held-out-tests) came from, the `files`, the `command`, its `exit_code`, whether it `passed`, and the end of its `output`. The run reports it, and the eval report and comparison read it |

### Route

`route.json` has these fields:

| Field | Value |
| --- | --- |
| `playbook` | The file name of a playbook in `skills/core/playbooks` |
| `reason` | One sentence on why the playbook fit |
| `principles` | File names from `skills/core/references/principles` |
| `checks` | The commands that the agent ran |
| `screens` | Each screen that the change touched: its `name`, and the file names of its `light` and `dark` screenshots in `screenshots/`. Optionally, its `before_light` and `before_dark` screenshots, both or neither, taken at the commit that the change starts from. A screen without them is new |

### Screenshots

`jidoka pr open` force-pushes the screenshots as one commit to the ref
`refs/jidoka/screenshots/<job id>`. The commit holds only the screenshots and a `screens.json` that
lists them. Its message has `[skip ci]`.

- The pull request shows them in a **Screenshots** section before the route, by their URL on the
  forge. Each screen shows in light and dark, with its "before" beside its "after". A screen with
  no "before" shows **New screen**.
- A screen listed without a "before" keeps the "before" that the ref held for a screen with the
  same name. A later run of the job does not have to take it again.
- A reader who can read the repository sees them.
- If the screenshots cannot be pushed, the section shows the reason, and the pull request still
  opens. A "before" that is missing or not valid shows its reason in its place, beside the "after".
- The ref is not a branch, so it stays out of the branch list and out of default clones. Nothing
  deletes it, so the images still show after the pull request merges.

### Checks file

`checks.json` has `head`, the commit that `jidoka check` ran on, and `checks`. Each check is a
[repository check](merging.md#repository-checks) with these fields:

| Field | Value |
| --- | --- |
| `name` | The name of the check |
| `command` | The command that it ran |
| `result` | `pass` or `fail` |
| `exit_code` | The exit code, or `-1` when the check was stopped or could not run |
| `output` | The end of what it printed, with the secrets that Jidoka knows masked |
| `output_cut` | `true` when the start of the output is missing |

Each check keeps at most 16 KiB of output. A check keeps less when the file would be over 64 KiB,
and the passing checks lose theirs first.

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

Each command step runs with `sh -e`, in one workspace on one runner. The workspace starts empty,
so a clone of the repository is a step like any other. The steps run in order. The first command
that fails ends its step and the job, and Jidoka skips the steps after it.

Each step is a new process, so steps hand work on through files in the workspace. A step and
everything that it starts run at a lower CPU priority, niceness 10. A busy run then cannot starve
the control plane or anything else on the machine.

A pipeline that merges runs its last steps as a
[merge gate run](merging.md#merge-gate), in a workspace of their own.

Steps run headless, and nothing can answer a question in the middle of a step. `prompts/rules.md`
tells the agent to make the smallest reasonable choice, and to list each choice in
`assumptions.md` in the control directory. To pause between steps for a person, use a
[gate](#pause-a-job-for-approval).

After a job ends, Jidoka looks for an open pull request on `JIDOKA_BRANCH`, and records its number
on the job.

### Factory files on the runner

Each run carries the `agents/`, `prompts/`, `scripts/` and `skills/` of the factory to the runner,
so they work on any runner, local or Kubernetes. The runner writes them under `$JIDOKA_DIR`.
`$JIDOKA_DIR/scripts` is first on `PATH` after `jidoka` itself, so a step runs a script by its
file name. Nothing that a step writes can stand in for `jidoka`. Under the
[local sandbox](sandbox.md), steps can read these files but not change them.

### Timeouts

A run has three timeouts:

- **`timeout`** counts the time that the run runs, not the time that it waits.
- **`idle_timeout`** stops a step that prints nothing for that long, 15 minutes unless the step
  sets one. The job fails and says why. A hung agent then frees its runner slot, and does not hold
  it until the deadline of the run.
- **`queue_timeout`** is how long the run can wait for a runner. With neither it nor
  `server.queue_timeout` set, a run waits as long as it takes.

An agent prints a line for each message and action, so only one tool call that takes that long
stays quiet. Give such a step a longer `idle_timeout`.

Each of these timeouts, and the `timeout` of a step or a gate, must be `1s` or more. The factory
does not load with a shorter one.

A step that hits a timeout gets SIGTERM and five seconds to exit cleanly, then Jidoka kills it.
Jidoka keeps the usage that a harness reported before then. A harness that reports its cost only
when it finishes, such as Claude Code, shows none.

### Queue timeout

Without a queue timeout, a run that no online runner can take stays queued for good, because
`timeout` counts only the time a run runs. Every run counts: the first, a retry, a rerun, a resumed
run and a merge gate run.

If no runner claimed the run when its queue timeout passes, Jidoka cancels the run and the job
fails. The error names what no online runner had, such as a label, a harness or the isolation. It
can also say that no runner was online. The job does not retry, because its run would only wait
again. Its tracker and `notify.webhook` hear of the failure as of any other.

A run keeps the queue timeout that it was queued with. A reload or a restart of the control plane
does not change it. A runner that claims the run a moment before the timeout passes keeps it.

### Loops

An agent in a loop keeps printing, so no timeout finds it early. The job page shows, while the step
runs, a tool call that the agent keeps making with the same input and the same result:

- 3 failures in a row
- 10 successes in a row, because to read a file again or to poll is often fine

Other calls in between do not count, so a loop of several calls shows too. The runner compares
hashes of the input and the result, and keeps neither. Jidoka stops nothing.

### How retries work

- A retry runs the failed run again. A run that resumed after an approved gate resumes there
  again, from the same checkpoint and with the same time left, so nobody approves twice.
- The job stays `working` while it waits for a retry.
- A failed run's retry posts why and when it starts, such as
  `Lint failed. Retry 1 of 2 starts in 1m.` Nobody is notified until the last retry fails. The job
  then fails as a run with no retries does.
- A reply, rerun or gate approval from a person, and a PR Steward run, count lost runners and
  failed runs from zero again. A rerun by a person counts the retries of PR Steward from zero
  too. A reply or a pull request comment that runs the job again does too.
- A run retries as the factory that it was queued with says, so a reload changes only the runs
  queued after it. PR Steward reads the current factory and `github.steward_retries` each time it
  looks.

These runs never retry:

- A run whose push was [held](merging.md#push-guard), because the same change would be held
  again. A person decides at once.
- A run that went over its [budget](budgets.md), because a retry would spend it again. The job
  goes to the inbox on Home, and a person runs it again with a higher budget.
- A run that the control plane refused: its pipeline is gone, its checkpoint cannot be read, or it
  has no token.
- A run whose agent reported `failed`.
- An automated job that reached a gate with no timeout.

### Usage limits

A Claude Code or Codex subscription can run out of its session or weekly allowance in the middle
of a job. Jidoka then keeps the work, waits until the limit resets, and resumes at the step that
hit the limit.

- **How Jidoka sees it.** `jidoka agent` reads the limit in what its harness reports. Claude Code
  reports a `rate_limit_event` that rejects a request. Codex, or an agent through ACP, prints the
  message "You've hit your usage limit". It then exits with status `75`, and records when the limit
  resets. When the harness names no time, it tries again 15 minutes later.
- **While it waits.** The job stays `working` and holds no runner. Its next run starts a minute
  after the limit resets, at the step that hit it. The run starts from the checkpoint that it saved
  there, with the run timeout that was left. The steps before it do not run again.
- **A limit at checkout.** A limit at or before `checkout` saved no checkpoint, so the run that
  ended runs again, as a retry does.
- **What it posts.** The job posts one line, such as
  `Claude Code hit its usage limit. Resuming at review at 15:46 UTC (1 of 3).` The job page says
  what it waits for, and nobody is notified.
- **The project cap.** A job that waits longer than an hour gives up its place under the
  `max_running_jobs` cap of its project. It takes a place again when its run starts.
- **Too many waits.** `retries` is how often a job waits for a usage limit, and `max_wait` is how
  far ahead a reset can be. Past either, the job fails, and its message says when the limit resets.
- **Other retries.** The retries of a failed run never start for a usage limit, because they would
  only hit it again. A reply from a person counts the waits from zero, but keeps the wait, because
  the limit holds until it resets.

### How gates pause and resume

- **Pause.** When a runner reaches a `gate` step, it reads the `details` file, if the gate names
  one. It then saves a checkpoint of the workspace. The checkpoint holds the pinned base commit,
  the commits after it, the changes not committed, the control files and the `details` file. The
  runner frees its slot and deletes its workspace, and the control plane moves the job to
  `waiting`.
- **Tell people.** The waiting count on the Dashboard goes up. If `notify.webhook` is set, Jidoka
   posts an alert with the fixed `gate.message` and the URL of the job, never `details`. A job
   from [GitHub Issues](github-issues.md) or [Linear](linear.md) also comments on its issue.
- **Approve.** The control plane moves the job back to `working`, and queues a run that resumes at
   the step after the gate. Any online runner that matches the `runs_on` and the harnesses of the
   pipeline can take it. The runner runs `checkout`, restores the checkpoint at the exact pinned
   commit, and goes on from the next step.
- **Send back.** The control plane moves the job back to `working`, and queues a run that resumes at
   the step in `send_back_to`. That run restores the same checkpoint, so the agent works on the
   change that the person read. Its prompt ends with the person's message and comments. Each comment
   has its path, its line and the code of that line.
- **Deny, time out or cancel.** The job goes from `waiting` to `cancelled`, and no other run is
   queued. The control plane finds the gates whose `gate.timeout` passed by itself.

- A checkpoint at a gate differs from a checkpoint after a failure. If it is over `4 MiB`, or the
  git snapshot fails, the run fails at once. Jidoka does not park a job that it cannot resume.
- The pinned commit means that a push to `main` after the pause never swaps the code that a person
  approved.
- The overall timeout of a job counts only the time that it runs. The time that a job waits at a
  gate does not use it.
- The details show in a safe `<pre>` block on the job page.
- A job can go back any number of times. Each time starts its [budget](budgets.md) from zero, as a
  reply does.
- Of the files in `$JIDOKA_DIR`, a checkpoint keeps only the [control files](#control-files), the
  `details` file and the files that triggers read. If the step in `send_back_to` reads another
  file, name that file in `details`.

### Triggers and `on_merge`

A linked job runs on its own. It has its own `runs_on`, `timeout`, `harness`, `model`, `effort`,
`advisor` and `steps`. You can keep deploy credentials on `runs_on: [deploy]` runners only. You can
inspect, rerun or cancel a linked job on its own. To cancel a parent does not cancel the children
that started already.

Each linked job gets:

- the `repo` and the first `prompt` of the parent
- `source: trigger` and `parent_job_id`, and a `source_url` to the parent job when
  `server.public_url` is set
- each `vars` value of the parent whose name the child pipeline declares in `inputs:`, with the
  `vars:` of the trigger over them
- `JIDOKA_PARENT_JOB_ID` in each step, and `JIDOKA_MERGE_SHA` for an `on_merge` trigger.
  `JIDOKA_MERGE_SHA` is the merge commit on the base branch, after a merge commit, a squash merge
  or a rebase merge.

A `trigger` step does not call the control plane in the middle of a run. It works the same on
local, Docker and Kubernetes runners, with no network in the sandbox. The runner records each
pipeline to start and reports them when the run finishes or pauses at a gate. The control plane
creates each child once, even if the report comes twice.

`on_merge` fires once, when the pull request of the parent job becomes merged. Jidoka can merge it
automatically, a person can merge it, or it can be merged already when a run completes. It does not
fire in these cases:

- the pull request stays open
- the pull request closes without a merge
- the job never opened a pull request
- the parent job was `cancelled`
- the entry has a `sample`, and the sample leaves the parent job out

The choice of a `sample` depends only on the ID of the parent job, the name of the target pipeline
and the rate. The same job therefore always gets the same choice, also after a retry or a reload of
the factory. Two entries with the same pipeline and the same `sample` start for the same jobs.

The parent's job page lists its children and the jobs that they started. Each row has the pipeline
or repository, the state, the pull request and a link. The child's job page links back to its
parent. Each row on Jobs shows the pipeline of the job.

A rerun of a parent from the start can fire its `trigger` steps again. A run that resumes after a
gate skips the earlier steps, and does not fire the triggers before the gate again.

The factory checks the triggers when it loads and reloads, after it applies `extends`:

- Every target pipeline must exist.
- `vars` cannot set the reserved `repo`, or an input that the child does not declare.
- Each required input of the child must come from `vars:`, or be declared on the parent pipeline.
- The graph of `trigger` steps and `on_merge` edges must have no cycle. A cycle such as
  `A -> B -> A` fails the load or reload.
- For a trigger with `from`, every name in `pipelines` must exist, and counts as an edge for the
  cycle check. The control plane checks required inputs when the step runs, because the entries
  give them.

### Linked jobs from a file

A step wrote the file, so Jidoka trusts nothing in it. It checks the file twice.

The runner checks the file first. The step fails if the file is missing, is not such an array, has
another field, or has more than `max` entries. The step's output lists each job that it asks for.

The control plane then checks each entry:

- Each `repo` must be the repository of the job, or a project that names it as its
  [home](home-repository.md).
- Each `pipeline` must be one of `pipelines`. Its `vars` must be inputs of that pipeline, with each
  required input given.
- There are at most `max` entries, at every depth.

If any entry fails, none of the linked jobs of the run start. The job fails at the trigger step
with the reason, and does not retry, because half a change across repositories is worse than none.
As each linked job starts, Jidoka asks whether the person that the job acts for can write to its
repository. It does so for every linked job ([Security](../SECURITY.md)).

Each linked job gets the repository, prompt, title and pipeline of its entry. It also gets the
`vars` of the parent that the pipeline declares, with the `vars` of the entry over them. The source
key of each job holds the place of its entry in the file. A crash or a second report then starts
each job once.

A checkpoint keeps the file, and any other file that a trigger's `from` names. A gate can then
come between the step that writes the file and the trigger. The run that resumes after the gate
reads the plan that the first run wrote.

The gate shows each job that the trigger steps after it, up to the next gate, would start. It reads
the file as it was when the run paused. For each job, it shows the repository, title, pipeline,
inputs and whole prompt, and the jobs under it. A person approves those jobs, not a summary that an
agent wrote.

A step between the gate and the trigger can change the file. If the trigger step then reports
other jobs than the gate showed, none start, and the job fails at the trigger step. If no step
wrote the file yet, the gate says that it cannot show the jobs.

### Jobs under another job

An entry under `on_merge` or `on_pr` forms a tree. No job waits for another to start, and only a
job under `on_pr` waits for another to merge.

- The job of each entry starts the entries under it as its own linked jobs.
- An entry under `on_merge` works as the [`on_merge:`](#triggers-and-on_merge) of a pipeline does,
  on the same event and with the same `JIDOKA_MERGE_SHA`. A job can have both.
- An entry under `on_pr` starts when a run of the job succeeds with its pull request open. The two
  pull requests then move forward side by side, and the one under `on_pr` merges second. See
  [The merge waits for the job above it](#the-merge-waits-for-the-job-above-it).
- The control plane checks every entry, at every depth, as it checks the top ones, when the
  trigger step reports them. `max` counts them all.
- A job under another can start days later. When it starts, its repository must still be the
  repository of the plan or one of its projects, and its pipeline must still exist. If not,
  Jidoka logs it and leaves it out, and the entries beside it start. Jidoka also asks again whether
  the person the job acts for can write to its repository.
- A linked job keeps the entries under it, so a reload or a restart loses nothing. The source key
  of each holds its place, so it starts once.

The entries under `on_merge` do not start if the job fails before its pull request opens. They also
do not start if the job is cancelled, or its pull request closes without a merge. The entries under
`on_pr` do not start if the pull request never opened. If a person merges the pull request of a
failed job, the entries under `on_merge` start, as an `on_merge:` of a pipeline would.

#### The merge waits for the job above it

A job under `on_merge` starts after the job above it merged, so its pull request cannot merge
first. A job under `on_pr` starts earlier, to save time. Its change can use what the job above it
adds, such as a new field of an API. So it must not reach its default branch first.

- **The merge waits.** The control plane holds the merge of a job under `on_pr`. When its checks
  pass and the job above it did not merge yet, the job stays `pr_ready` and posts that its merge
  waits. It holds no runner and no project place while it waits.
- **The merge of the job above goes on with it.** When the control plane sees that merge, it wakes
  each job that waits for it. The job then looks at its pull request again, under the
  [merge rules](merging.md#merge-rules), and posts that the other job merged first.
- **The job fails when the other cannot merge.** Its pull request closes without a merge, or its
  job is cancelled, fails or ends with no merge. Then the waiting job fails, and says why. Its pull
  request stays open, for a person to merge or close.
- **The order comes from the tree.** A job under `on_pr` waits for the job above it. No file and no
  agent names the job to wait for, so nothing that a run reads can change the order.
- **A restart loses nothing.** The job keeps the wait (`awaits_merge`), so a restart or a new leader
  goes on waiting.

Only the merge that the control plane makes waits. A person can still merge the pull request on the
forge or from the web app. A pull request left open for a person, such as one whose merge gate
holds it, does not wait either.

### Work across repositories as one piece of work

A change across four repositories is five jobs and four pull requests. Jidoka shows them as one
piece of work.

- **The page of the plan** lists each linked job under the job that started it. It shows the
  repository, title, state and pull request of each, and how the checks of the pull request stand.
  Jidoka asks the forge for the checks while the page loads. A count such as "2 of 4 merged" sits
  beside them. A job that waits for another pull request to open or merge says what it waits for, or
  that it will not start and why.
- **The pull request of each linked job** ends with a line that links the job of the plan, when
  [`server.public_url`](configuration.md) is set. A reviewer of one pull request then finds the
  others.
- **The issue stays open until the work is done.** When the plan works on an issue, no pull request
  of the work closes it. The pull request of the plan and of each linked job says
  `Part of acme/home#12` in place of `Closes`, or `#12` in the home repository itself.
  `jidoka pr open` also turns a closing keyword that an agent wrote before that issue into
  `Part of`.
- **Private issues stay private.** A pull request in a public project never names the issue of a
  home repository that is not public. It leaves the line out when Jidoka cannot tell whether a
  repository is public.
- **The last merge** of the work posts one comment on the issue that lists every pull request of
  the work. A public issue counts the pull requests in repositories that are not public, and names
  none of them.

The work is done when no linked job is still to start. Every job of the work must end with
its pull request merged, or with nothing to change. Jidoka leaves the issue for a person to close,
because a person knows whether something is missing. An issue on a tracker that is not a forge, such
as Linear, gets `Part of` lines but no comment.

### Live output from an agent

`jidoka agent` turns the event stream of each harness into one line for each message or action, as
it happens:

```
Claude Code started with <model>
▸ Read internal/server.go
▸ Run go test ./...
Finished after 12 turns in 3m10s, $0.42
```

- Lines that start with `▸` are actions. The job page shows the latest one as the current action
  of a `running` job.
- Through ACP, the last line reads `Finished in 3m10s, $0.42`, because ACP counts no turns. It reads
  `Finished in 3m10s, cost unknown` when the agent reported no cost. When the turn fails, the step
  log ends with what the adapter wrote to stderr.
- An agent with no `model:` shows the model that its harness said it started with.

`jidoka agent` also records the tokens and cost that the agent reports, so the job page and the
Dashboard can count them. Codex and agy report tokens but no cost. An
[`acp` agent](agents-and-skills.md#run-any-agent-that-speaks-acp) can report neither. `jidoka agent` prices the
tokens of such an agent from [`prices.yaml`](budgets.md#prices), if it has a price for the model.
If not, its step shows the cost as not reported, and a total that leaves it out ends in `+`.

## Limits

- A pipeline has no branches, loops or parallel steps. To review and then fix, write the review
  step and then the fix step.
- Nothing can answer a question in the middle of a step. Use a gate to pause between steps.
- The factory files that a run carries, with every [project overlay](agents-and-skills.md#add-a-project-overlay),
  must be under 4 MiB.
- Loop detection shows nothing for a harness whose stream holds no tool results. Examples are
  the stream of Pi, and the stream of Codex for a web search.
- A usage limit that needs a person to buy credits, or a spend cap, does not reset by itself. It
  fails the run as any failure does.
- A job cannot start after two other jobs have both merged.
- A merge is not a deploy. If the storefront needs the API to be live, its pipeline must check it.
