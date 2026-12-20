# Vision

Jidoka is a job runner for coding agents. A job is a prompt, an agent and a host. You run it by
clicking **Run**, on a schedule, or from a trigger, and the whole team sees every run, step by
step.

Think of a Jenkins job in which each step is an agent that works headless. "Triage open PRs" is a
file in your repository. It runs Codex on your VM every weekday at 9. Anyone can click **Run** to
start it now with a different prompt.

## What we build

- **Saved jobs.** A saved job is a file in git with a prompt, a repository, an agent, a host and
  an optional schedule. The web app lists them, each with a **Run** button and its last result.
  Run takes the saved prompt, or an edited one for that run.
- **Any trigger.** A job starts from the **Run** button, a schedule, an assigned Linear issue,
  `curl` against the run API, or a bot through MCP. Every caller has its own token, which you can
  revoke.
- **One-off jobs.** The New job form takes a repository and a prompt, and runs the defaults.
- **Any agent.** Claude Code, Codex, Antigravity, Pi or any other command. Each agent has a small
  adapter script that takes the prompt and runs headless. Jidoka is not an agent.
- **Any host.** A runner is a small daemon on a laptop, a VM or Kubernetes. It asks the control
  plane for work, so it needs no inbound route. Runners carry labels such as `vm`, and report
  which agents they have. A job runs only where its host label and its agent match.
- **One place for the team.** One control plane holds every job and run. Anyone who is signed in
  sees what is queued and running, what each running agent does now, and the result.
- **Headless runs.** Steps run headless and never stop in a step to ask a question. An agent does
  the work, lists its assumptions, and ends with a result that a person reviews: a pull request,
  comments or a report. A job can also pause between steps at an explicit approval gate.
- **Narrow credentials.** Each run gets GitHub tokens for its own repository that expire after an
  hour. Model and tracker keys stay on runners.

## Design rules

- **Files in git are the source of truth.** `config.yaml`, pipelines, agents, prompts, scripts
  and skills change by pull request. Automations can live in `factory/automations/`, or you can
  create them in the web app.
- **Ship no example jobs.** Jidoka installs one pipeline, `default`, and no saved jobs. Each team
  writes the jobs that it uses.
- **A pipeline is a straight list of steps.** Steps run in order in one workspace, and the first
  step that fails ends the run. A pipeline has no loops, branches or parallel steps. A `gate` step
  can pause between steps for human approval. A `trigger` step or an `on_merge` rule can start a
  downstream pipeline as a linked child job.
- **Jobs ship themselves.** The default pipeline opens a pull request, and a merge gate rates its
  risk. The pipeline waits for the checks, and merges the pull request when the risk is low. A
  team can add a review by a second agent.
- **People decide when jobs merge.** Every project starts in observe mode, where a person merges,
  until a team turns on that project's auto-merge. How a job ships is a prompt in the factory that
  a team edits. Branch protection and the GitHub token's permissions are the real limits on a step.
- **Simple over clever.** Fewer settings, fewer pipelines, short docs.

## Out of scope

- An agent. Adapters run agents that already exist.
- A visual workflow editor, or a general workflow engine.
- A tracker or a code host.

## What is built

### Jobs and pipelines

- The run API, pipelines, schedules and headless jobs.
- One-off jobs with the `default` pipeline, and the **New job** form.
- A top-level **Automations** section. An automation lives in a file or in the database, with an
  optional cron schedule. It can change the prompt, the harness or the model for one run.
- Pipeline inputs. A pipeline declares them with `inputs:`, and each step gets them as
  `JIDOKA_INPUT_<NAME>`. The run API, the New job form, automations in files and in the web app,
  MCP and triggers can all supply them.
- `extends`, with steps placed by `before:` or `after:`.
- Workspace checkpoints (`run_checkpoints`). A failed run can resume from a chosen step. A job
  pauses at a human approval gate and resumes cleanly, and holds no runner slot while it waits.
- Human approval gates: `gate:` steps with a `message`, an optional `timeout`, and `details` in
  `$JIDOKA_DIR`. People decide gates from the web app, the run API or MCP. Jidoka sends a webhook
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
- An **MCP server** (`POST /mcp`). Bots and team assistants can list jobs and automations, and run
  jobs with optional pipeline `vars`. They can follow status and output, approve or deny gates,
  and cancel jobs. Each uses a scoped token (`read` or `run`), which you can revoke alone.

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

Nothing is queued. The open issues hold what comes next.
