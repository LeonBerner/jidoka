# Vision

Jidoka is a job runner for coding agents, on machines that you own. A job is a prompt, an agent
and a host. You start it from the web app, the run API, a schedule or a trigger. An agent does the
work, and a person decides on the result, which is usually a pull request.

Jidoka becomes first a tool for one person. The plan is that this person starts it with one
command, works in the terminal, and answers what needs them in one list. The parts for a team
stay, and a team can use them.

The aim is a set of parts to build with, with few opinions about how you work.

## What holds today

[What is built](#what-is-built) has the full list.

- **Your machines, your data.** Jidoka has no hosted service of ours and no account with us.
  Nobody but you holds your data. Jidoka has no relay and no telemetry of ours.
- **Any agent.** Claude Code, Codex, Antigravity, Pi or any other command. Each agent has a small
  adapter that takes the prompt and runs headless. Jidoka is not an agent.
- **Any host.** A runner is a small daemon on a laptop, a VM or Kubernetes. It asks the control
  plane for work, so it needs no inbound route. Runners on several machines work today.
- **Any trigger.** A job starts from the **Run** button, a schedule, an assigned Linear issue, or
  a call of the run API. Every caller has its own token, which you can revoke.

## The plan

Nothing in this list exists yet. [What comes next](#what-comes-next) gives the order.

- **One command.** One person starts Jidoka on one machine with one command and no settings file.
- **The terminal first.** A terminal interface becomes the main interface. Its first screen is
  the inbox: one list of what needs you. You approve, send back or open an entry with one key. The
  web app stays.
- **A command for each action.** Each action on a job becomes a command that can print JSON. A
  script or an agent can then do all that a person can do. An agent skill, which Jidoka installs,
  says how.
- **Parts, not a fixed workflow.** Jidoka gives steps, agents, gates, triggers, events and an API.
  The aim is that what is built in uses only those parts, so you can replace it or build something
  else. A new workflow is then a pipeline or a recipe, and not a feature of the engine.
- **Only your changes in your folder.** The defaults move into the program. Your folder then holds
  only the files that you change, and a command shows what is in effect and where it comes from.
- **Safe by default.** A step will run in a sandbox by default, and it will not reach the controls
  of Jidoka. Today the sandbox is off by default, as [Security](SECURITY.md#runners) says. Safety
  is the one place where Jidoka has a firm opinion. You can still change each default.
- **The same program on each machine.** Later each machine runs the same program, and one of them
  has the main role. The first version targets one machine, and its design keeps more possible.

## Design rules

These rules hold today.

- **A pipeline is a straight list of steps.** Steps run in order in one workspace, and the first
  step that fails ends the run. A pipeline has no loops, branches or parallel steps. A `gate` step
  can pause between steps for human approval. A `trigger` step or an `on_merge` rule can start a
  downstream pipeline as a linked child job.
- **Headless runs.** A step never stops to ask a question. An agent does the work, lists its
  assumptions, and ends with a result that a person reviews.
- **People decide when jobs merge.** Every project starts in observe mode, where a person merges.
  Branch protection and the permissions of the GitHub token are the real limits on a step.
- **Narrow credentials.** With a GitHub App, each run gets GitHub tokens for its own repository
  that expire after an hour. The model keys that you list stay in the proxy of the runner.
- **Simple over clever.** Fewer settings, fewer pipelines, short docs.

## Rules that the first version adds

These rules do not hold yet. [#844](https://github.com/LeonBerner/jidoka/issues/844) has the work.

- **One built-in pipeline.** Jidoka has one pipeline, `default`. Other pipelines are recipes in
  the docs.
- **A step cannot reach the controls of Jidoka.** It cannot approve or merge its own work, read
  the credential of the person, or write a file that Jidoka trusts.
- **A file that Jidoka trusts never comes from the workspace of a job.** An agent writes there.
- **Every interface uses the API.** The terminal interface, the commands and the web app hold no
  rules of their own.
- **Promise little, and keep it.** A later decision names the small surface that Jidoka keeps
  stable. The candidates are the commands that print JSON, their exit codes and a revision of the
  API.

## Out of scope

- An agent. Adapters run agents that already exist.
- A hosted service of ours, an account with us or a relay.
- A visual workflow editor, or a general workflow engine.
- A tracker or a code host.
- A terminal. Jidoka needs no special one.

## What is built

### Jobs and pipelines

- The run API, pipelines, schedules and headless jobs.
- One-off jobs with the `default` pipeline, and the **New job** form.
- A top-level **Automations** section. An automation lives in a file or in the database, with an
  optional cron schedule. It can change the prompt, the harness or the model for one run.
- Pipeline inputs. A pipeline declares them with `inputs:`, and each step gets them as
  `JIDOKA_INPUT_<NAME>`. The run API, the New job form, automations in files and in the web app,
  and triggers can all supply them.
- `extends`, with steps placed by `before:` or `after:`.
- Workspace checkpoints (`run_checkpoints`). A failed run can resume from a chosen step. A job
  pauses at a human approval gate and resumes cleanly, and holds no runner slot while it waits.
- Human approval gates: `gate:` steps with a `message`, an optional `timeout`, and `details` in
  `$JIDOKA_DIR`. People decide gates from the web app or the run API. Jidoka sends a webhook
  alert for a gate, and comments about it on the Linear issue.
- Linked job triggers: `trigger:` steps, and a top-level `on_merge:` that passes
  `JIDOKA_PARENT_JOB_ID` and `JIDOKA_MERGE_SHA`. Jidoka finds cycles when it loads a pipeline. The
  web app links parent and child jobs. The hand-off works in a sandbox, on local, Docker and
  Kubernetes runners.
- Agent files. Each step names an agent in `factory/agents/`, which picks its harness (Claude Code,
  Codex, Pi or Antigravity), its model and its prompt.
- Jidoka stops a step that prints nothing for its `idle_timeout`.
- Retries. Each pipeline's `retry:` block says how often, and after how long a backoff, its jobs run
  again. A lost runner retries three times in all unless the block says otherwise. A failed or
  timed-out run never retries unless it says so. A pull request whose checks failed goes to PR
  Steward. The job's workflow waits out the backoff.

### Runners

- Local, Docker and Kubernetes runners. The Docker runner ships with hardened defaults, and runs
  gVisor with one line, `runtime: runsc`.
- Runner labels and `runs_on:` routing. Jobs, and triggered downstream pipelines such as deploys,
  run only on runners that advertise the labels that they require.
- Harness matching. Runners report which harnesses they have, and a job goes only to a runner that
  has the agents that it needs.
- Live runs on every runner. Each step's agent messages and actions stream to the job page as
  they happen. The job list shows the current step and the elapsed time. Each step records its
  agent, harness, model, tokens and cost, and a failed job says why it failed.

### Control plane and access

- YAML configuration in the repository, created by `jidoka init`. `jidoka reload` applies a change
  to the factory, the repositories or Linear without a restart of the control plane.
- PostgreSQL (`DATABASE_URL`), `leader_leases` in the database, GitHub OAuth sign-in, invites in
  the database, and 3-role RBAC (`admin`, `member`, `viewer`).
- Tokens with roles and scopes. Operator tokens have the full, the `run` or the `read` scope.
  Runner tokens can only take work and report on their own runs.
- Short-lived tokens for one repository each, from a GitHub App. A local runner takes a new one
  before each step.

### Web app

- **Home**, with the gates that wait on you.
- **Jobs**, a list with a badge for each state, such as `Waiting for CI`, `Needs you` and `Gate`,
  and for the pipeline and the merge-gate risk.
- **Pipelines**, **Agents**, **Automations**, **Runners** and **Settings**. Settings holds
  projects, the GitHub App, Linear, tokens, the team and your account.
- Each job's step view. It has the Gate panel, links to parent and child jobs, and the merge-gate
  verdict. It shows the `Held` state on `merge`, and has **Run again** and a rerun from a step.

### Shipping

- Jobs that ship themselves. A `merge-gate` that only reads rates the blast radius of a change. It
  judges against `factory/prompts/merge-policy.md`, or a repository's `.jidoka/merge-policy.md`.
  Every project starts in observe mode.
- **PR Steward**. It queues bounded runs that fix or rebase a pull request when CI checks fail, or
  when parallel merges cause a branch conflict. It tries as often as the pipeline's
  `retry.checks_failed` says, or `github.steward_retries` when the pipeline does not say.
- An optional review by a second agent, which a pipeline can add.
- Review where reviewers already are, on GitHub and Forgejo. A request for changes, a comment on
  the diff, or a `/jidoka` command on the pull request sends the job back to work.

### Integrations

- Linear. When you delegate an issue to the Jidoka app, a job starts in the repository that the
  issue's project or team maps to. Jidoka moves the issue as the job goes. It stops the job when
  someone unassigns the issue, or the issue leaves In Progress.
- Webhook notifications (`notify.webhook` and `server.public_url`). Jidoka posts short alerts in
  the Slack format when a job pauses at an approval gate, needs a person, or fails.

## What comes next

- **The first version for one person.** It builds [the plan](#the-plan) and the
  [rules that the first version adds](#rules-that-the-first-version-adds).
  [#844](https://github.com/LeonBerner/jidoka/issues/844) has the parts.
- **The new name and the new look.** [#913](https://github.com/LeonBerner/jidoka/issues/913) has
  the parts. The README and the landing page change with them.
- **Two weeks of use.** What they show decides the order of the rest.
- **Ideas for later.** Each one has an issue with the label `later`. Among them are a plan that
  splits into small jobs, separate agents for separate roles in one job, scripts, and the phone.
