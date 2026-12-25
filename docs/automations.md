# Automations

An automation starts a job with a fixed prompt, on a schedule or when someone runs it. You can
create an automation on the Automations page of the web app, which stores it in the control
plane database. You can also check it into the factory, as `factory/automations/<name>.md`.

## Add an automation to the factory

1. Write the file `factory/automations/<name>.md`:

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

   Quote `schedule`, because a cron line can start with `*`.

2. For an automation that runs only when someone runs it, leave out `schedule` and `timezone`.
3. Run `jidoka reload`.

## Run an automation now

Open Automations in the web app and run the automation there. A program can call
`jidoka.v1.AutomationService/RunAutomation` with a token and the `name` of the automation. The
call can also give any of the fields in [Run overrides](#run-overrides). Each run appears as a
normal job on the Jobs page.

## Automation fields

| Field | Required | What it sets |
| --- | --- | --- |
| `schedule` | No | A cron line of five fields, in quotes. Without it, the automation runs only when someone runs it |
| `timezone` | With `schedule` | The time zone of the schedule, such as `UTC`. A schedule needs one, and an automation without a schedule must not set one |
| `repo` | Yes | The repository, written as in `github.repositories`. It must be in that list. An automation from the web app can use a repository added in Settings → Projects |
| `base_branch` | No | The branch the pull request is based on. The default is the default branch of the repository |
| `pipeline` | Yes | The pipeline. It must name a pipeline of the factory |
| `harness`, `model`, `effort`, `advisor` | No | Overrides for the agents of the pipeline. `advisor` is only for `claude` |
| `runs_on` | No | Host labels, added to the `runs_on` of the pipeline |
| `vars` | No | Values for the `inputs:` of the pipeline. They must satisfy the inputs that the pipeline declares |
| `budget` | No | A cap on each job, in place of the budget of the pipeline. [Budgets](budgets.md) gives the units |
| `daily_budget` | No | A cap on all the runs of the automation in a UTC day |

## Run overrides

Each field replaces the value of the automation for that run only.

| Field | What it replaces |
| --- | --- |
| `prompt` | The prompt. It must not be empty |
| `repository` | The repository. It must be connected |
| `baseBranch` | The base branch. An empty string is the default branch of the repository |
| `pipeline` | The pipeline. It must exist |
| `options` | The `harness`, `model`, `effort` and `advisor` of the automation. An option that you leave out keeps its value, and an empty string lets the agents of the pipeline choose. A different `harness` clears the options that you leave out |
| `runsOn` | The host labels of the automation, which add to those of the pipeline. An empty list leaves only those of the pipeline |
| `inputs` | The input values |

## How it works

- Missed scheduled runs collapse into one run.
- No job starts while the last job of the automation is active. A job that is `waiting` at a
  gate is active.
- An automation that someone saved on the Automations page acts for that person. Its schedule
  pauses while that person cannot start jobs, and starts again when they can.
  [People](people.md) says when a person can start jobs.

## Limits

An automated job can stop at a `gate:` step only if that gate sets a `timeout:`. Without a
timeout, the gate could stop the schedule for as long as nobody decides. A job that reaches a gate
with no `timeout:` fails at once.
