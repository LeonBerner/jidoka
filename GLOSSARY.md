# Jidoka

Jidoka runs coding agents on a team's own machines. Work comes in as jobs, each job runs
a pipeline of steps on a runner, and the result is usually a pull request.

Use these words in code, docs, the UI and issues.

## Work

**Job**:
One piece of work: one pipeline, one repository and one branch, `jidoka/<job id>`.
_Avoid_: ticket, task, build

**Run**:
One attempt to carry out a job on a runner, from its first step to its last or to a gate.
A job has a new run each time it is retried, rerun, replied to or resumed.
_Avoid_: attempt, execution

**Step**:
One entry in a pipeline, run in order inside a run: a shell command, an agent, a gate or a
trigger.
_Avoid_: stage, task

**Gate**:
A step that pauses a job until a person approves or denies it.
_Avoid_: approval step, checkpoint

**Job source**:
Where a job came from: the web app, the run API, MCP, an automation, a trigger, an issue
tracker, or an eval.
_Avoid_: channel

**Eval**:
A replay of past jobs with a candidate factory, to compare what each job did with what its
replay does. Each replay is an eval job. An eval job starts from the commit that its job
started from, and keeps the candidate for every run. It starts no linked job and tells no
tracker or webhook. Jidoka never merges an eval job's pull request. It closes the pull request
and deletes its branch when the eval job ends. The hash of its candidate's snapshot names an
eval.
_Avoid_: benchmark, experiment, test run

**Candidate factory**:
A factory that an eval tries, usually the factory directory with changes that are not yet
reloaded.
_Avoid_: draft factory, staging factory

**Trial**:
One of an eval's replays of the same job, numbered from 1. An eval replays each job in 1 to 5
trials, and each trial is an eval job of its own. The spread between trials shows how much of a
difference is noise.
_Avoid_: attempt, repetition, sample

**Held-out tests**:
The test files that a job's merged pull request changed. An eval job's merge gate run copies
them onto the eval job's work and runs them with `jidoka holdout`. They say whether a replay's
code does what the job's own code did, which the merge gate does not judge. They judge an eval
when the evals that it is compared with ran them for the same jobs.
_Avoid_: hidden tests, golden tests, oracle tests

**Intake**:
The one path that every request takes to become a job. A request that intake has seen before
does not make a second job.
_Avoid_: ingestion, import

**Acts for**:
Who a job writes to the forge on behalf of: a team member, an allowed app, a tracker's allowed
users, or the operator of the host. The forge must let a team member write to the job's repository.
A rerun or a reply makes the job act for whoever asked for it, and a linked job acts for whoever its
parent does.
_Avoid_: owner, on behalf of, impersonates

**Starter**:
The person who started a job, or saved the automation that did. The job's commits and pull request
name them. It never changes, unlike who the job acts for.
_Avoid_: author, requester, creator

**Linked job**:
A job that another job started through a trigger. The job that started it is its parent.
_Avoid_: sub-job, downstream build

**Trigger**:
A `trigger:` step or an `on_merge:` rule that starts a linked job. A `trigger:` step with `from`
starts one for each entry of a file that an earlier step wrote. An entry's `on_pr` and
`on_merge` list the linked jobs that its own job starts when its pull request opens or merges.
_Avoid_: hook, chain (and never for a schedule)

**Schedule**:
When an automation starts a job by itself, written as a cron expression.
_Avoid_: trigger, timer

## Factory

**Factory**:
The files in git that say how Jidoka does work: pipelines, agents, prompts, scripts, skills and
automations.
_Avoid_: config, playbooks

**Pipeline**:
A named, straight list of steps that a job runs, with optional inputs.
_Avoid_: preset, workflow, playbook

**Agent**:
A file that picks a harness, a model and a prompt for the steps that name it.
_Avoid_: bot, assistant

**Effort**:
How hard an agent's model thinks, as one of the levels its harness takes.
_Avoid_: reasoning effort, thinking level

**Advisor**:
A second model that an agent can consult while it works. Only the Claude Code harness has one.
_Avoid_: reviewer, second agent

**Harness**:
A coding agent program that Jidoka runs headless, such as Claude Code, Codex, Pi or Antigravity.
_Avoid_: agent CLI, tool, model

**Automation**:
A job definition kept to be started again, by hand or on a schedule, from the factory or
the web app.
_Avoid_: cron job, saved job, routine

**Input**:
A named value that a pipeline declares and a job supplies, available to every step.
_Avoid_: variable, parameter, argument

**Factory snapshot**:
The exact factory and run settings that a run was queued with. Jidoka keeps them so that a
reload never changes a run that is already queued. An eval job keeps its candidate's snapshot for every run.
_Avoid_: pin, version

**Correction**:
Something a person did to change what an agent did on a job that merged. It is a review
comment or a reply that a commit or a run followed before the merge. It can also be a commit of
their own on the job's branch. Only people who may start jobs make corrections.
_Avoid_: feedback, review, intervention

**Lesson**:
One thing people keep correcting, kept with every piece of its evidence: the job, the pull
request link and the exact quote. A lesson is a candidate until its evidence comes from enough
jobs. Then Jidoka proposes it in a pull request that a person merges or closes. It is a
project's lesson when all of its evidence comes from that project, and shared otherwise.
_Avoid_: memory, observation, learned rule, insight

**Lessons pass**:
A job that reads the corrections on jobs merged since the last pass and groups them into
lessons. It opens one factory pull request with the lessons that qualify and the rules that no
longer earn their place. It runs as an automation, weekly by default.
_Avoid_: learning run, retro, reflection

**Project overlay**:
The prompts and skills in `factory/projects/<repo>/`, which apply only to that project's jobs.
Jidoka adds its prompt after the shared prompt of the same name. Its skill takes the place of
the shared skill of the same name.
_Avoid_: project factory, override, repo config

## Skills

**Skill**:
A folder under `skills/` with a `SKILL.md` that tells an agent how to work, in any harness.
_Avoid_: prompt, rule

**Router**:
The `core` skill. An agent reads it first, and it sends the agent to a playbook and to the
principles that apply. Its review mode is for an agent that judges a change instead of making one.
_Avoid_: dispatcher, orchestrator

**Context tokens**:
An estimate, at four bytes a token, of what Jidoka gives an agent before its task. This covers
the agent's system prompt, the router, and the repository's `CLAUDE.md` and `AGENTS.md`. The
system prompt holds where the agent works, `prompts/rules.md`, the skills index and the agent
file's prompt. A run's context tokens are its agents' context tokens added up.
_Avoid_: context budget, prompt size

**Route**:
What an agent says about how it did its step, in `route.json`. It gives the playbook that the
agent followed and why, the principles that changed a decision, the checks it ran, and the
screens it changed. The pull request shows it. The job page shows it on the run, beside each of
the run's agent steps.
_Avoid_: trace, plan

**Plan**:
`plan.md` in the control directory: a job's change cut into numbered pieces, `T1`, `T2` and on,
in build order, each small enough to review in a few minutes. A plan step writes it before
`implement`, which builds one commit for each piece. So a person can review the pull request
commit by commit. A plan says what to build, and a route says how the agent did the work.
_Avoid_: spec, task list

**Transcript**:
An agent step's log, read as what the agent did: what it said, each tool call with what it
acted on and why it failed, and how it ended. The job page reads it from the log, which is all
that Jidoka keeps of an agent's stream.
_Avoid_: trace, conversation, raw stream

**Screenshots ref**:
`refs/jidoka/screenshots/<job id>`, which holds the screenshots of the screens that a job
changed, before and after the change. So its pull request can show them side by side without
carrying them in its diff. A later run of the job keeps the "before" that an earlier run took. It
is not a branch, and Jidoka never deletes it, so a merged pull request's images keep working.
_Avoid_: screenshots branch, image branch, assets branch

**Playbook**:
The steps for one kind of work inside a step, such as a bug fix or a refactoring. It is not a
pipeline.
_Avoid_: recipe, procedure

**Principle**:
A short rule that an agent reads only when its trigger fires, such as "fix root causes".
_Avoid_: guideline, best practice

## Running

**Control plane**:
The server that holds every job and hands runs to runners. It never runs a step.
_Avoid_: server, backend, coordinator

**Runner**:
A daemon that asks the control plane for runs and executes their steps: on a laptop, a VM, a
Docker host or a Kubernetes cluster.
_Avoid_: worker, agent, executor

**Label**:
A name that a runner advertises, such as `gpu`, that a pipeline or job can require with
`runs_on`.
_Avoid_: tag, selector

**Isolation**:
How strongly a runner keeps a run from the machine that it runs on: `none`, `process`, `container`,
`gvisor` or `microvm`, weakest first. A runner's isolation follows from its `runner.yaml`, and a
pipeline can require at least one level with `isolation:`.
_Avoid_: sandbox level, trust level

**Orchestrator**:
What starts, signals and cancels jobs and decides when to look at each. Jidoka has one, the
durable orchestrator, which runs each job as a workflow.
_Avoid_: scheduler, coordinator

**Control-plane role**:
The part of the control plane that one process runs, chosen with `jidoka start --role`: `api`,
`scheduler`, `fanout`, or `all`, the default. The `scheduler` role runs the orchestrator and
the rest of the leader's work. The `fanout` role serves the streams that watch jobs. It is not
the fan-out of a pipeline into linked jobs.
_Avoid_: tier, service, mode

**Workflow**:
The DBOS workflow that the durable orchestrator runs for one job. It holds no job state: it
waits for a wake or a deadline, then takes one step on its job. It is never a pipeline.
_Avoid_: process, saga

**Lease**:
A runner's hold on the run that it is executing. Heartbeats renew it. When it expires, the
control plane gives the run to another runner.
_Avoid_: lock, claim

**Workspace**:
The directory that a run's steps work in. Every run starts with an empty one, or with a copy of
its project's warm workspace.
_Avoid_: sandbox, checkout

**Warm workspace**:
A project's workspace after its setup ran at the default branch, which a runner keeps and copies
into each later run of that project.
_Avoid_: snapshot, environment, cache image

**Checkpoint**:
The saved state of a run's workspace, so that a failed or gated job can resume from a step.
_Avoid_: snapshot, save point

**Retry policy**:
How often, and after how long a backoff, a job runs again by itself after one kind of failure.
The kinds are a lost runner, a failed run, a pull request whose checks failed, a review bot that
asks for changes, and a usage limit. A pipeline sets one for each kind with `retry:`.
_Avoid_: retry strategy, attempts

**Usage limit**:
The session or weekly allowance of a harness's subscription, such as Claude Code's or Codex's,
which resets by itself at a time that the harness names. A job whose step hits it waits,
holding no runner, and resumes at that step when it resets.
_Avoid_: rate limit, quota

## Shipping

**Forge**:
A code host that Jidoka opens and merges pull requests on, such as GitHub or Forgejo.
_Avoid_: git host, SCM, provider

**Forge account**:
A person's account on a forge, linked to them by the forge's ID for it, which never changes.
Sign-in with GitHub links their github.com account. An admin links the others.
_Avoid_: identity, connected account

**Tracker**:
An issue tracker that starts jobs and hears back about them, such as Linear or GitHub Issues.
_Avoid_: issue source, ticketing system

**Project**:
A repository that Jidoka is allowed to work on.
_Avoid_: repo (in UI copy), workspace

**Home repository**:
The repository that holds the instructions, skills and docs that several projects share. It is a
project itself, and has no home repository of its own. Each project that uses it names it with
`home`.
_Avoid_: home (alone in UI copy, where **Home** is a page of the web app, and since a step has a
home directory too), hub, parent repository

**Budget**:
What a job may spend over its runs, in tokens, US dollars or both, set with `budget:` on a
pipeline. A step's own `budget:` caps that step in one run. A job's spend counts from when it
was created, or from when a person last replied or ran it again. It counts across the job's
retries and PR Steward's runs. A job that goes over fails as **over budget** and never retries
by itself. A person runs it again with a higher budget. An automation's `budget:` sets its jobs' in place of
the pipeline's.
_Avoid_: quota, cost cap (a provider's spend limit is its own)

**Daily budget**:
What all the runs of a project, or of an automation's jobs, may spend in a UTC day, set with
`daily_budget`. A run counts on the day that it ends. A run that would start past it fails its
job as **over budget**.
_Avoid_: daily cap (a **project cap** counts jobs, not spend), quota

**Project cap**:
How many of a project's jobs may run at once, set with `max_running_jobs`. A job holds one of
its project's places from when a runner claims its run. It holds the place until it stops
working or waiting at a gate. So the later runs of the same work never wait for a place.
_Avoid_: concurrency limit, quota

**Observe mode**:
The mode that a project is in while its `auto_merge` is off, as every project is at first. The
merge gate rates each pull request and comments its verdict, and a person merges.
_Avoid_: shadow mode, dry run, trial mode

**Agreement**:
How often the merge gate's verdict matched what a person did with the pull request that it
judged. It is **too loose** when the gate would have merged what the person changed or closed. It
is **too strict** when the gate held what the person merged as it was.
_Avoid_: accuracy, precision, confidence

**Merge gate**:
The step that rates a pull request's risk against the merge policy and decides whether
Jidoka may merge it without a person. It is not a gate: no person approves it.
_Avoid_: risk check, auto-merge check

**Push guard**:
The checks that `jidoka push` makes on a change before it leaves the workspace: protected paths,
size, secrets and the pipeline's own scanner. It holds a push. The merge gate and the tripwire
hold a merge. A **held push** waits for a person to allow it.
_Avoid_: push gate, patch policy, push check

**Merge gate run**:
The run that judges a job's pull request and hands it to the control plane. It runs the
pipeline's steps from `merge_gate_run:` on, after `checkout`. It runs them in a fresh workspace
at the head of the pull request that the job's earlier run opened. Only a merge gate run hands a
pull request over.
_Avoid_: gate run, ship run, review run

**Repository check**:
A command that a repository declares in `.jidoka/checks.yaml`, such as its linter or its unit
tests. `jidoka check` reads them from the base branch and runs all of them on every change before
the push. A check that still fails after a round of fixes fails the job. A formal check is about
one property and the code that it covers, and holds the merge instead.
_Avoid_: local CI, pre-push hook, test step

**Formal check**:
A check of one property of a repository's code, in `.jidoka/verify/<name>/SKILL.md`, that covers
every case in a stated scope. Its front matter names the code it covers and the commit at which it
last described that code. `jidoka verify` reads them from the base branch and runs the ones that
a change touches. A check that fails or drifted holds the merge.
_Avoid_: proof, verify skill

**Drift**:
What a formal check shows when code that it covers changed after its `sync_commit`, and the
change did not update the check.
_Avoid_: stale check, out of sync

**PR Steward**:
The part of Jidoka that queues a fix run for a job's pull request. It does this when the pull
request fails its checks, conflicts with its base branch, or gets a review that asks for changes.
_Avoid_: retry bot, fixer

**Check cause**:
Why a failed check failed, as the agent of PR Steward's fix run says in `check-cause.json` before
it changes code. It is `regression`, `fails_on_base`, `flaky` or `unknown`, with a sentence of
evidence.
_Avoid_: diagnosis file, verdict

**Rerun of a check**:
Jidoka asks the forge to run a flaky or cancelled check again at the same head commit, with no
push. It is not a rerun of a job, which starts a run.
_Avoid_: retry, retrigger
