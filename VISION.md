# Vision

Jidoka is a job runner for coding agents. A job is a prompt, an agent and a host. You
run it by clicking **Run**, on a schedule, or from a trigger, and the whole team sees every
run, step by step.

Think of a Jenkins job, but each step is an agent that works headless. "Triage open PRs" is a
file in your repository. It runs Codex on your VM every weekday at 9, and anyone can click
**Run** to start it now with a different prompt.

## What we are building

- **Saved jobs.** A saved job is a file in git with a prompt, a repository, an agent, a host
  and an optional schedule. The web app lists them, each with a **Run** button and its
  last result. Run takes the saved prompt or an edited one for that run.
- **Any trigger.** The **Run** button, a schedule, a Linear issue that someone assigns, `curl`
  against the run API, or a bot through MCP. Every caller has its own revocable token.
- **One-off jobs.** The New job form takes a repository and a prompt and runs the defaults.
- **Any agent.** Claude Code, Codex, Antigravity, Pi or any other command. Each agent has a
  small adapter script that takes the prompt and runs headless. Jidoka is not an agent.
- **Any host.** A runner is a small daemon on a laptop, a VM or Kubernetes. It asks the
  control plane for work, so it needs no inbound route. Runners carry labels such as `vm`,
  and report which agents they have. A job runs only where its host label and agent match.
- **One place for the team.** One control plane holds every job and run. Anyone who is signed
  in sees the dashboard, what is queued and running, what each running agent is doing right
  now, and the result.
- **Headless runs.** Steps run headless and never stop in a step to ask a question. An agent
  does the work and lists its assumptions. It ends with a result that a person reviews: a pull
  request, comments or a report. Or the run pauses between steps at an explicit approval gate.
- **Narrow credentials.** Each run gets GitHub tokens for its own repository that expire
  after an hour. Model and tracker keys stay on runners.

## Design rules

- **Files in git are the source of truth.** `config.yaml`, pipelines, agents, prompts,
  scripts and skills change by pull request. Automations can live in `factory/automations/`,
  or a person can create them in the web app.
- **Ship no example jobs.** Jidoka installs one pipeline, `default`, and no saved jobs.
  Each team writes the jobs it uses.
- **A pipeline is a straight list of steps.** Steps run in order in one workspace, and the first
  that fails ends the run. A pipeline has no loops, branches or parallel steps. A `gate` step can
  pause between steps for human approval. A `trigger` step or an `on_merge` rule can start a
  downstream pipeline as a linked child job.
- **Jobs ship themselves.** The default pipeline opens a pull request and has a merge gate rate
  its risk. It waits for the checks, and merges the pull request when the risk is low. A team can
  add a review by a second agent. Every project starts in observe mode, where a person merges,
  until a team turns on the auto-merge of that project. How a job ships is a prompt in the
  factory that a team edits. Branch protection and the permissions of the GitHub token are the
  real limits on a step.
- **Simple over clever.** Fewer settings, fewer pipelines, short docs.

## What is not in scope

- An agent. Adapters run agents that already exist.
- A visual workflow editor or a general workflow engine.
- A tracker or code host.

## Where it is

Built and merged:

- The run API, pipelines, schedules and headless jobs. Local, Docker and Kubernetes runners.
  The Docker runner has hardened defaults, and one line turns on gVisor (`runtime: runsc`).
- YAML configuration in the repository, which `jidoka init` creates. `jidoka reload` reloads it
  live. An edit to the factory, a repository or Linear needs no restart of the control plane.
- One-off jobs with the `default` pipeline, the **New job** form, and a top-level
  **Automations** section. An automation lives in a file or in the database. It can have a cron
  schedule, and it can override the prompt, harness or model for one run.
- PostgreSQL (`DATABASE_URL`), `leader_leases` in the database, GitHub OAuth sign-in,
  invites in the database, and RBAC with three roles (`admin`, `member`, `viewer`).
- An **MCP server** (`POST /mcp`). Bots and team assistants use it with scoped bearer tokens
  (`read` and `run`), and each token is revocable on its own. Through it they can do these
  things:
  - list jobs and automations
  - run jobs, with optional pipeline `vars`
  - follow status and output
  - approve or deny gates
  - cancel jobs
- The web app, with these screens:
  - Dashboard, which includes the count of waiting gates.
  - Jobs, as a board of four columns or a paginated list. It shows the badges `Waiting for CI`,
    `Needs you` and `Gate`, the pipeline, and the risk from the merge gate.
  - Automations.
  - The step view of each job. It shows the Gate panel, links to parent and child jobs, and the
    verdict of the merge gate. It also shows the `Held` state on `merge`, and **Run again** or a
    rerun from a step.
  - Runners.
  - Settings: projects, GitHub App, Linear, tokens, team, pipelines, agents and account.
- Pipeline inputs and `extends` step placement (`before:` and `after:`). Jidoka exposes each
  entry of `inputs:` as `JIDOKA_INPUT_<NAME>`. The Run API, the New job form, automations in
  files and in the UI, MCP and triggers can all set them.
- Workspace checkpoints (`run_checkpoints`). A failed run can resume from a chosen step. A run can
  pause at a human approval gate and resume cleanly, and hold no runner slot while it waits.
- Human approval gates: `gate:` steps with `message`, an optional `timeout`, and `details` in
  `$JIDOKA_DIR`. A person can decide a gate from the web UI, the Run API or MCP. Jidoka sends
  webhook alerts and Linear comments for gates.
- Linked job triggers: `trigger:` steps and a top-level `on_merge:`, which pass
  `JIDOKA_PARENT_JOB_ID` and `JIDOKA_MERGE_SHA`. Jidoka finds cycles at load time, and shows links
  to parent and child jobs. The handoff to the runner is safe in the sandbox, on local, Docker
  and Kubernetes runners.
- Runner labels and `runs_on:` routing. A job, and a downstream pipeline that it triggers such as
  a deploy, runs only on runners that advertise the required labels.
- Live runs across local, Docker, and Kubernetes runners. Each step's agent messages and
  actions stream to the job page as they happen. The board shows the current step and elapsed
  time, and each step records its agent, harness, model, tokens and cost. A failed job says
  why it failed.
- Short-lived tokens for one repository from a GitHub App. A local runner takes a new one
  before each step.
- Tokens with roles and scopes. Operator tokens have the full, the `run` or the `read` scope.
  Runner tokens can only take work and report on their own runs.
- Agent files: each step names an agent in `factory/agents/`, which picks its harness
  (Claude Code, Codex, Pi or Antigravity), its model and its prompt.
- Harness matching. Runners report which harnesses they have, and a job goes only to a
  runner that has the agents it needs.
- Jobs that ship themselves. A read-only `merge-gate` judges the blast radius against
  `factory/prompts/merge-policy.md` or a repository's `.jidoka/merge-policy.md`. Every project
  starts in observe mode. **PR Steward** requeues bounded runs that fix or rebase a pull request.
  It does that when CI checks fail, or when parallel merges cause a branch conflict. It does it as
  often as the pipeline's `retry.checks_failed` says, or `github.steward_retries` when the
  pipeline does not say. A pipeline can add a review by a second agent.
- Review where reviewers already are, on GitHub and Forgejo. A request for changes, a comment on
  the diff or a `/jidoka` command on the pull request sends the job back to work.
- Linear. When someone delegates an issue to the Jidoka app, a job starts in the repository that
  the issue's project or team maps to. Jidoka moves the issue as the job goes. It stops the job
  when someone unassigns the issue, or when the issue leaves In Progress.
- Webhook notifications (`notify.webhook` and `server.public_url`). They post short alerts that
  Slack can read when a job pauses at an approval gate, needs a person, or fails.
- Runs that stall stop, and failed runs retry with backoff. Jidoka stops a step that prints
  nothing for its `idle_timeout`. Each pipeline's `retry:` block says how often its jobs run
  again, and after how long a backoff, in these cases:
  - after a lost runner: three times in all, unless the block says otherwise
  - after a failed or timed-out run: never, unless the block says so
  - after a pull request whose checks failed (PR Steward)

  The job's workflow waits out the backoff.

## Next

Nothing is queued. Open issues hold what comes next.
