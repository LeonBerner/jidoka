# Glossary

Jidoka runs coding agents on a team's own machines. Work comes in as jobs, each job runs a
pipeline of steps on a runner, and the result is usually a pull request.

Use these words in code, docs, the UI and issues. Each term has one meaning. The `_Avoid_` line
under a term lists the words that it replaces.

## Work

**Job**:
One piece of work: one pipeline, one repository and one branch, `jidoka/<job id>`.
_Avoid_: ticket, task, build

**Run**:
One attempt to carry out a job on a runner, from its first step to its last or to a gate. A job
has a new run each time it retries, resumes, or gets a rerun or a reply.
_Avoid_: attempt, execution

**Step**:
One entry in a pipeline, run in order inside a run: a shell command, an agent, a gate or a
trigger.
_Avoid_: stage, task

**Gate**:
A step that pauses a job until a person approves it, sends the job back or denies it. A job that
a person sends back runs again from an earlier step, and then reaches the gate again.
_Avoid_: approval step, checkpoint

**Job source**:
Where a job came from: the web app, the run API, MCP, an automation, a trigger, an issue tracker,
or an eval.
_Avoid_: channel

**Eval**:
A replay of past jobs with a candidate factory, to compare what each job did with what its replay
does. Each replay is an eval job, which starts from the commit its job started from and keeps the
candidate for every run. An eval job starts no linked job, and tells no tracker or webhook. Jidoka
never merges an eval job's pull request, and closes it and deletes its branch once the eval job
ends. The hash of the candidate's snapshot names the eval.
_Avoid_: benchmark, experiment, test run

**Candidate factory**:
A factory that an eval tries, usually the factory directory with changes not yet reloaded.
_Avoid_: draft factory, staging factory

**Trial**:
One of an eval's replays of the same job, numbered from 1. An eval replays each job in 1 to 5
trials, and each trial is an eval job of its own. The spread between trials shows how much of a
difference is noise.
_Avoid_: attempt, repetition, sample

**Held-out tests**:
The test files that a job's merged pull request changed. An eval job's merge gate run copies them
onto the eval job's work and runs them with `jidoka holdout`. They say whether a replay's code
does what the job's own code did, which the merge gate does not judge. Jidoka judges an eval by
them when the other evals in the comparison ran them for the same jobs.
_Avoid_: hidden tests, golden tests, oracle tests

**Intake**:
The one path that every request takes to become a job. A request that it saw before does
not make a second job.
_Avoid_: ingestion, import

**Acts for**:
The one that a job writes to the forge for. It is a team member, an allowed app, a tracker's
allowed users, or the operator of the host. The forge must let a team member write to the job's
repository. A rerun or a reply makes the job act for whoever asked for it. A linked job acts for
whoever its parent acts for.
_Avoid_: owner, on behalf of, impersonates

**Starter**:
The person who started a job, or saved the automation that did. The job's commits and pull request
name them. The starter never changes, unlike who the job acts for.
_Avoid_: author, requester, creator

**Linked job**:
A job that another job started through a trigger. The job that started it is its parent.
_Avoid_: sub-job, downstream build

**Forked job**:
A job that tries the work of another job another way, with a different prompt, harness or model. A
person forks the other job, and the forked job starts from the same commit on its own branch. Each
of the two jobs has its own pull request, and the person keeps one. A forked job is not a linked
job. Only a person merges its pull request.
_Avoid_: clone, copy, variant, retry

**Trigger**:
A `trigger:` step or an `on_merge:` rule that starts a linked job. A `trigger:` step with `from`
starts one for each entry of a file that an earlier step wrote. An entry's `on_pr` and `on_merge`
list the linked jobs that its own job starts when its pull request opens or merges.
_Avoid_: hook, chain (and never for a schedule)

**Schedule**:
When an automation starts a job by itself, written as a cron expression.
_Avoid_: trigger, timer

## Factory

**Factory**:
The files in git that say how work is done: pipelines, agents, prompts, scripts, skills and
automations.
_Avoid_: config, playbooks

**Pipeline**:
A named, straight list of steps that a job runs, with optional inputs.
_Avoid_: preset, workflow, playbook

**Agent**:
A file that picks a harness, a model and a prompt for the steps that name it.
_Avoid_: bot, assistant

**Effort**:
How hard an agent's model thinks, as one of the levels that its harness takes.
_Avoid_: reasoning effort, thinking level

**Advisor**:
A second model that an agent can consult while it works. Only the Claude Code harness has one.
_Avoid_: reviewer, second agent

**Harness**:
A coding agent program that Jidoka runs headless, such as Claude Code, Codex, Pi or Antigravity.
_Avoid_: agent CLI, tool, model

**Automation**:
A job definition kept to be started again, by hand or on a schedule, from the factory or the web
app.
_Avoid_: cron job, saved job, routine

**Input**:
A named value that a pipeline declares and a job supplies, available to every step.
_Avoid_: variable, parameter, argument

**Factory snapshot**:
The exact factory and run settings that Jidoka queued a run with. Jidoka keeps it so that a reload
never changes a run already queued. An eval job keeps its candidate's snapshot for every run.
_Avoid_: pin, version

**Correction**:
Something that a person did to change what an agent did on a job that merged. It is a review
comment or a reply that a commit or a run followed before the merge. It can also be a commit of
their own on the job's branch. Only people who can start jobs make corrections.
_Avoid_: feedback, review, intervention

**Lesson**:
One thing that people keep correcting, kept with every piece of its evidence: the job, the pull
request link and the exact quote. A lesson is a candidate until its evidence comes from enough
jobs. Then Jidoka proposes it in a pull request that a person merges or closes. It is a project's
lesson when all of its evidence comes from that project, and shared otherwise.
_Avoid_: memory, observation, learned rule, insight

**Score**:
How good a merged change is, from 1 to 5, with a short summary. A scorer job gives it to the job
whose merge started it, the scored job. A score never changes the scored job. It is apart from the
merge gate's verdict, which decides whether a change can merge.
_Avoid_: grade, rating, verdict

**Lessons pass**:
A job that reads the corrections on jobs merged since the last pass, and groups them into
lessons. It opens one factory pull request with the lessons that qualify, and with the rules that
no longer earn their place. It runs as an automation, weekly by default.
_Avoid_: learning run, retro, reflection

**Project overlay**:
The prompts and skills in `factory/projects/<repo>/`, which apply only to that project's jobs.
Jidoka adds its prompt after the shared prompt of the same name. Its skill takes the place of the
shared skill of the same name.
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
An estimate, at four bytes a token, of what Jidoka gives an agent before its task. That is its
system prompt, the router, and the repository's `CLAUDE.md` and `AGENTS.md`. The system prompt
holds where the agent works, `prompts/rules.md`, the skills index and the agent file's prompt. A
run's context tokens are its agents' added up.
_Avoid_: context budget, prompt size

**Route**:
What an agent says about how it did its step, in `route.json`. It names the playbook that the
agent followed and why, the principles that changed a decision, the checks it ran, and the screens
it changed. The pull request shows it. The job page shows it on the run, beside each of the run's
agent steps.
_Avoid_: trace, plan

**Plan**:
`plan.md` in the control directory: a job's change cut into numbered pieces, `T1`, `T2` and on,
in build order. Each piece is small enough to review in a few minutes. A plan step writes it before
`implement`, which builds one commit per piece, so a person can review the pull request commit by
commit. A plan says what to build, and a route says how the agent did the work.
_Avoid_: spec, task list

**Transcript**:
An agent step's log, read as what the agent did. It shows what the agent said, each tool call with
what it acted on and why it failed, and how it ended. The job page reads it from the log, which is
all that Jidoka keeps of an agent's stream.
_Avoid_: trace, conversation, raw stream

**Screenshots ref**:
`refs/jidoka/screenshots/<job id>`, which holds the screenshots of the screens that a job changed,
before and after the change. Its pull request can then show them side by side without carrying
them in its diff. A later run of the job keeps the "before" that an earlier run took. It is not a
branch, and Jidoka never deletes it, so a merged pull request's images keep working.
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
A daemon that asks the control plane for runs and executes their steps. It runs on a laptop, a
VM, a Docker host or a Kubernetes cluster.
_Avoid_: worker, agent, executor

**Label**:
A name that a runner advertises, such as `gpu`, that a pipeline or a job can require with
`runs_on`.
_Avoid_: tag, selector

**Isolation**:
How strongly a runner keeps a run from the machine it runs on: `none`, `process`, `container`,
`gvisor` or `microvm`, weakest first. A runner's isolation follows from its `runner.yaml`. A
pipeline can require at least one level with `isolation:`.
_Avoid_: sandbox level, trust level

**Orchestrator**:
What starts, signals and cancels jobs, and decides when to look at each. Jidoka has one, the
durable orchestrator, which runs each job as a workflow.
_Avoid_: scheduler, coordinator

**Control-plane role**:
The part of the control plane that one process runs, chosen with `jidoka start --role`: `api`,
`scheduler`, `fanout`, or `all`, the default. The `scheduler` role runs the orchestrator and the
rest of the leader's work. The `fanout` role serves the streams that watch jobs. It is not the
fan-out of a pipeline into linked jobs.
_Avoid_: tier, service, mode

**Workflow**:
The DBOS workflow that the durable orchestrator runs for one job. It holds no job state: it waits
for a wake or a deadline, then takes one step on its job. A workflow is never a pipeline.
_Avoid_: process, saga

**Lease**:
A runner's hold on the run that it executes. Heartbeats renew it. When it expires, the control
plane gives the run to another runner.
_Avoid_: lock, claim

**Workspace**:
The directory that a run's steps work in. Every run starts with an empty one, or with a copy of
its project's warm workspace.
_Avoid_: sandbox, checkout

**Warm workspace**:
A project's workspace after its setup ran at the default branch. A runner keeps it and copies it
into each later run of that project.
_Avoid_: snapshot, environment, cache image

**Checkpoint**:
The saved state of a run's workspace, so that a failed or gated job can resume from a step.
_Avoid_: snapshot, save point

**Retry policy**:
How often, and after how long a backoff, a job runs again by itself after one kind of failure. The
kinds are a lost runner, a failed run, failed checks, a review bot that asks for changes, and a
usage limit. A pipeline sets a policy for each kind with `retry:`.
_Avoid_: retry strategy, attempts

**Usage limit**:
The session or weekly allowance of a harness's subscription, such as Claude Code's or Codex's. It
resets by itself at a time that the harness names. A job whose step hits it waits, and holds no
runner. The job resumes at that step once the limit resets.
_Avoid_: rate limit, quota

## Shipping

**Forge**:
A code host that Jidoka opens and merges pull requests on, such as GitHub or Forgejo.
_Avoid_: git host, SCM, provider

**Forge account**:
A person's account on a forge, linked to them by the forge's ID for it, which never changes.
A sign-in with GitHub links their github.com account. An admin links the others.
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
_Avoid_: home (alone in UI copy, where **Home** is a page, and a step has a home directory), hub, parent repository

**Budget**:
What a job can spend over its runs, in tokens, US dollars or both, set with `budget:` on a
pipeline. A step's own `budget:` caps that step in one run, and an automation's `budget:` replaces
the pipeline's for its jobs. A job's spend counts across its retries and PR Steward's runs. It starts
from zero when a person replies to the job, reruns it or sends it back.

A job that goes over fails as
**over budget**, and never retries by itself. A person runs it again with a higher budget.
_Avoid_: quota, cost cap (a provider's spend limit is its own)

**Daily budget**:
What all the runs of a project, or of an automation's jobs, can spend in a UTC day, set with
`daily_budget`. A run counts on the day it ends. A run that would start past the daily budget
fails its job as **over budget**.
_Avoid_: daily cap (a **project cap** counts jobs, not spend), quota

**Project cap**:
How many of a project's jobs can run at once, set with `max_running_jobs`. A job holds one of its
project's places from when a runner claims its run until it stops working or waiting at a gate.
So the later runs of the same work never wait for a place.
_Avoid_: concurrency limit, quota

**Observe mode**:
What a project is in while its `auto_merge` is off, as every project is at first. The merge gate
rates each pull request and comments its verdict, and a person merges.
_Avoid_: shadow mode, dry run, trial mode

**Agreement**:
How often the merge gate's verdict matched what a person did with the pull request that it
judged. It is **too loose** when the gate approved a pull request that the person then changed
or closed. It is **too strict** when the gate held what the person merged as it was.
_Avoid_: accuracy, precision, confidence

**Merge gate**:
The step that rates a pull request's risk against the merge policy, and decides whether Jidoka can
merge it without a person. It is not a gate, because no person approves it.
_Avoid_: risk check, auto-merge check

**Push guard**:
The checks that `jidoka push` makes on a change before it leaves the workspace: protected paths,
size, secrets and the pipeline's own scanner. It holds a push, and the merge gate and the tripwire
hold a merge. A **held push** waits for a person to allow it.
_Avoid_: push gate, patch policy, push check

**Merge gate run**:
The run that judges a job's pull request and hands it to the control plane. It runs the pipeline's
steps from `merge_gate_run:` on, after `checkout`, in a fresh workspace. The workspace is at the
head of the pull request that the job's earlier run opened. Only a merge gate run hands a pull
request over.
_Avoid_: gate run, ship run, review run

**Repository check**:
A command that a repository declares in `.jidoka/checks.yaml`, such as its linter or its unit
tests. `jidoka check` reads them from the base branch, and runs all of them on every change before
the push. A check that still fails after a round of fixes fails the job. A formal check is about
one property and the code it covers, and holds the merge instead.
_Avoid_: local CI, pre-push hook, test step

**Formal check**:
A check of one property of a repository's code, in `.jidoka/verify/<name>/SKILL.md`, that covers
every case in a stated scope. Its front matter names the code that it covers, and the commit at
which it last described that code. `jidoka verify` reads the checks from the base branch, and runs
the ones that a change touches. A check that fails or drifted holds the merge.
_Avoid_: proof, verify skill

**Drift**:
What a formal check shows when code that it covers changed after its `sync_commit`, and the change
did not update the check.
_Avoid_: stale check, out of sync

**PR Steward**:
The part of Jidoka that queues a fix run on a job's pull request. It does so when the pull request
fails its checks, conflicts with its base branch, or gets a review that asks for changes.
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
