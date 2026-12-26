# Budgets and prices

A **budget** caps what a job may spend, in tokens, US dollars or both. A job that runs with nobody
watching, such as an automation's job or PR Steward's runs, then costs at most one budget. A
**daily budget** caps what many jobs spend together in a UTC day. Prices let Tsune show a cost,
and hold a dollar cap, for an agent whose harness reports only tokens.

## Set a job budget

1. Add a `budget:` block to the pipeline, and a `budget:` to any step that needs its own cap:

   ```yaml
   # pipelines/ours.yaml
   description: Run the default steps with a budget.
   extends: default
   budget:
     tokens: 2000000     # every agent's input and output tokens
     usd: 10             # what the agents cost
   steps:
     - name: implement
       budget: { tokens: 500000 }   # this step, in one run
   ```

2. If the budget has only `usd`, check that each agent's cost is known. Its harness must report
   a cost, or `factory/prices.yaml` must price its model, as [Price a model](#price-a-model) says.
3. Run `tsune reload`.

An [automation](automations.md)'s `budget:` caps each job that it starts in place of the
pipeline's, unit by unit. A unit that it leaves out keeps the pipeline's.

## Set a daily budget

1. For a project that `config.yaml` lists, set `daily_budget` under
   [`projects`](configuration.md#control-plane-configyaml), such as `daily_budget: { usd: 50 }`.
   For a project added in the web app, set it on Settings → Projects.
2. For an automation, set `daily_budget:` in its file, or set it on the Automations page.
3. If you changed a file, run `tsune reload`.

## Price a model

Claude Code and Pi report what an agent cost. Codex and agy report only its tokens. An
[`acp` agent](agents-and-skills.md#run-any-agent-that-speaks-acp) reports a cost only if its adapter does.

1. Add the model to `factory/prices.yaml`, under the model name that its harness reports:

   ```yaml
   # US dollars per million tokens, by the model name the harness reports.
   # A model left out has no price, so its cost stays unknown.
   prices:
     - model: gpt-5.2-codex
       input: 1.25
       cached_input: 0.125   # optional, defaults to input
       output: 10.00
   ```

2. Run `tsune reload`. The job page and Insights then show the priced cost like any other.

## Run an over-budget job again

1. Open the job page, or find the job in Home.
2. Choose Run again. Tsune offers a higher budget, filled in at twice the cap that the job hit.
3. Accept or change the budget. The job carries on from the step that went over, and keeps the new
   budget for its later runs.

A step's own budget comes from the pipeline, so only a change there raises it. Run again on a job
that a daily budget stopped offers no higher budget. The job's own budget was not the one spent.
Raise the daily budget, or wait for the next UTC day, and the job can run again.

With the command line, you can set a budget each time that you run an ended job again. The job does not need to be
over its budget:

```sh
tsune job rerun j_5be2d863b6ca1daf --from implement --budget-tokens 4000000 --budget-usd 20
```

The new budget replaces the one that the job has. If you give only one of the two flags, the limit of the pipeline
holds for the other unit, if it has one. The budget of a step and a daily budget still stop the job.

## Budget settings

| Setting | Where | What it caps |
| --- | --- | --- |
| `budget:` | A pipeline | Everything the job's runs spend |
| `budget:` | A step | That step, in each run |
| `budget:` | An automation | Each job it starts, in place of the pipeline's budget |
| `daily_budget` | A project in `config.yaml`, or on Settings → Projects | Every run of the project's jobs in a UTC day |
| `daily_budget:` | An automation's file, or the Automations page | Every run of the automation's jobs in a UTC day |

Each takes `tokens`, `usd` or both. `tokens` counts every agent's input and output tokens. `usd`
counts what the agents cost.

## Price fields

| Field | Value |
| --- | --- |
| `model` | The model name that the harness reports |
| `input` | US dollars per million input tokens |
| `cached_input` | US dollars per million input tokens read from the provider's cache. Optional, and defaults to `input` |
| `output` | US dollars per million output tokens |

A model priced twice, a price below zero, or a row with no `input` or `output` stops the factory
from loading.

## How it works

### Job budgets

A pipeline's budget counts what the job spends from when it was created. When a person replies to
the job or runs it again, the count starts again. Retries and PR Steward's runs spend from the same
budget. A gate or a trigger runs no agent, so it takes no budget. A pipeline that `extends` another
inherits its budget, and each unit that it sets replaces the base's. A step that overrides a base
step inherits that step's budget the same way.

Before each step, the runner sets `TSUNE_BUDGET` to what the step may still spend. That is the
smaller of the step's budget and what is left of the job's. `tsune agent` stops an agent as soon as
its running total passes that, and prints `Stopped: over budget (2.1M tokens of 2M tokens)`.
Claude Code, Pi and an `acp` agent report as they go, so they stop mid-turn. Codex and agy report
at the end of a turn, so a step can go over by one turn.

After each step, the runner adds up what the step spent. A step past either cap fails the run
there, even when its command succeeded. The runner saves the workspace, as for any failed step. The
job fails as over budget and never [retries](pipelines.md#retries). Its log and Home say what it
spent against which cap, such as `Over budget: implement spent 2.1M tokens of the job's 2M tokens.`

A job whose budget is already spent fails before its next run starts.

### Daily budgets

A daily budget counts in a UTC day, the day that Insights counts by. A run counts once it ends,
toward the day that it ended in. Every run of a project's jobs counts toward the project's daily
budget. Every run of an automation's jobs counts toward the automation's.

Before a run starts, the control plane adds up what the day's runs spent. A run that would start at
or past either cap does not start, and its job fails as over budget:
`Over budget: the project has spent $20.40 of its daily $20.00 today (UTC), so the run did not start.`

### Prices

When an agent ends with no cost of its own, `tsune agent` prices its tokens. It looks up the model
that its harness said it used, then the model that the agent asked for. It prices the input tokens
read from the provider's cache at `cached_input`, the rest of the input at `input`, and the output
at `output`. A cost that the harness reported always stands, and the table never changes it. The
step log's last line still says what the agent itself reported.

Prices are part of the factory that a run keeps when it is queued. A reload never reprices a run
that waits.

## Limits

- A dollar cap holds only an agent whose cost is known. `tsune agent` refuses to start an agent
  under a dollars-only budget when its harness reports no cost and
  [`prices.yaml`](#price-fields) has no price for its model. Price the model or add `tokens`.
- A cap acts on what the harness reports, and `usage.json` sits in a directory that a step can
  write. A budget stops runaway cost, not an agent that forges its own usage.
- Codex and agy can go over a cap by one turn.
- Runs that started before a daily cap was reached finish, so the day can end a run or two past it.
