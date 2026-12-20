# Home repositories

A home repository holds what several repositories share: the `AGENTS.md` that points to each of
them, the skills, the standards, the glossary and the decisions that cross them. With Jidoka, a
job in any of those projects reads the home, and one request in the home can become a pull
request in each repository it touches.

This guide sets that up. [ADR 0026](adr/0026-one-repository-per-job-and-a-home-repository.md) says
why a job keeps one repository, and [Factory files](factory.md#the-home-repository) has the detail
of each part.

## Set up the home

1. **List the home and its projects** in `config.yaml`, and name the home for each project:

   ```yaml
   github:
     repositories: [acme/home, acme/storefront, acme/payments-api]
   projects:
     acme/storefront:
       home: acme/home
     acme/payments-api:
       home: acme/home
   ```

   Jidoka reads which projects belong to a home from this setting alone. It never reads them from
   the pointers in the home's `AGENTS.md`. The setting decides what a run's tokens reach, so a
   merged pull request in the home cannot widen it.
   [Configuration](configuration.md#home-repositories) has the rules, such as that a home has no
   home itself.

2. **Give the [GitHub App](github-app.md) access to every one of them**, the home included. A run
   in a project gets a token that only reads the home. A run in the home gets one that only reads
   the projects of each owner. Without the app, the runner's `GH_TOKEN` must reach them all, and
   Jidoka cannot narrow it ([Credentials](credentials.md#the-home-repositorys-token)).

3. **Run `jidoka reload`.** It prints a warning for each public project whose home is not public.

From then on, every job in `acme/storefront` clones `acme/home` beside its own repository. Jidoka
[tells its agents of the home](factory.md#what-an-agent-is-told-of-the-home): to read its
`AGENTS.md` first, the paths of its docs, and its skills.

## Start work in the home

A change across repositories starts as one job in the home that plans it. Copy the recipe and its
agent into the factory:

```sh
cp examples/pipelines/plan-across-repos.yaml factory/pipelines/
cp examples/pipelines/agents/plan-across-repos.md factory/agents/
jidoka reload
```

Then open an issue in the home, such as "Show the currency of each price everywhere". Start a job
with [`plan-across-repos`](../examples/pipelines/plan-across-repos.yaml) as its pipeline. With
[GitHub Issues](github-issues.md), put the trigger label and a `pipeline:plan-across-repos` label
on the issue ([Choose a pipeline per issue](trackers.md#choose-a-pipeline-per-issue)). Or choose
the pipeline on **New job**. The job:

1. **Clones the home** and, with `jidoka checkout --read --all`, every project that names it, to
   read. The job leaves out a project that whoever it acts for cannot read, and tells the agent so.
2. **Plans.** The `plan-across-repos` agent reads the home's `AGENTS.md` and the docs it points
   to. It searches every project for what the request touches. Then it writes `jobs.json`, with
   one entry for each repository that must change. Each entry has a prompt that stands on its own,
   since the agent that gets it sees only its own repository and the home. When the change makes one
   of the home's own docs wrong, one entry is for the home itself. When a project can use a change
   only once another has merged, its entry waits under that one's `on_merge`. It also writes
   `plan.md`, a short account of the jobs, which repositories need no change and which it could not
   read.
3. **Waits at a gate.** The job page shows `plan.md` and each job the plan would start: its
   repository, title, pipeline and whole prompt. Read the prompts. Each agent will get its prompt as
   written. An issue's text could have talked the plan into something you did not ask for.
   Deny to start nothing.
4. **Starts the linked jobs** once you approve. Each has its own branch, pull request, checks,
   merge gate and PR Steward. The plan's job opens no pull request of its own.

The plan's job page then shows the work as one: each linked job, its pull request and its checks,
and how many have merged. Each pull request says `Part of acme/home#12`, so no single one closes
the issue. The last merge posts a comment on the issue that lists them all
([Work across repositories](factory.md#work-across-repositories-as-one-piece-of-work)).

**When the request is unclear,** the plan starts nothing. It writes its questions to `result.md`
and lists no jobs, so the gate shows none: approve, and the job ends with the questions as its
result. Reply on the issue, and the job plans again with your answer.

**What holds the plan back.** It can start jobs only in the home and its projects. It can use only
the pipelines its trigger step lists (`default` in the recipe), and it can start at most 10 jobs. A
plan that breaks any of these starts nothing ([Linked jobs from a
file](factory.md#linked-jobs-from-a-file)). To let an entry ask for another pipeline, add it to
`pipelines:` in the recipe.

## What goes where

| What | Where | Why |
| --- | --- | --- |
| Skills, standards, the glossary, decisions that affect several projects and other shared docs | The home | Every project's agents read them, and one pull request changes them for all |
| Pointers to each project, and what each one does | The home's `AGENTS.md` | The planning agent reads it first to find its way |
| What is true of one repository: how to build and test it, its layout, its own decisions | That repository's `AGENTS.md` and docs | Its agents and its people read them there, with or without Jidoka |
| Jidoka's own pipelines, agents and prompts | The [factory](factory.md) | They decide how Jidoka runs, not what the code must be |
| Jidoka guidance for one project only | A [project overlay](factory.md#project-overlays), `factory/projects/<repo>/` | It reaches that project's jobs and no others |

A skill in the factory wins over one of the same name in the home, since the shipped agents depend
on the factory's ([Skills](factory.md#skills)). Do not copy the home's skills or docs
into the projects: they would drift, and the agents read the home already.

## Keep the factory in the home

`factory/` and `config.yaml` can live in the home too, so one repository holds everything shared.
Know what that means: whoever can merge into the home can change what every job runs. A merged
change to a pipeline, script or agent reaches every project once someone runs `jidoka reload`. A
change to the home's `AGENTS.md` or skills reaches every agent at its next run.

- **Protect `factory/` and `config.yaml`.** The merge gate's tripwire forces a person to review
  workflow files and agent settings, but not the factory. Add a `CODEOWNERS` entry and branch
  protection for those paths, and say in the home's `.jidoka/merge-policy.md` that a change to
  them is high risk.
- **Leave the home's `auto_merge` off** unless that protection is in place, since the linked job
  a plan starts in the home can change any file there.
- **Review what you reload.** `jidoka reload` loads the factory directory as it is on the control
  plane's disk, so pull, read the diff, then reload.

Keeping the factory in a repository of its own avoids all of this, at the cost of one more
repository to keep.

## Mix public and private repositories

An agent can quote what it read. Where that quote ends up decides who sees it.

- **A public project with a private home** can leak the home: a job in the project reads the home
  and may quote it in a pull request anyone can read. Give a public project a home only when
  everything in the home can become public.
- **A plan in a private home that reads a private project** writes prompts for the linked jobs.
  A linked job in a public project may quote its prompt in its pull request. Read the prompts
  at the gate with that in mind.
- **Readers of a repository see what its jobs quote** on the job page, even from repositories they
  cannot read themselves.
- **Issue links stay private.** A pull request in a public project never names the issue of a
  private home. The comment on a public issue counts the pull requests in private repositories
  without naming them.
- **A person who cannot read a project** leaves it out of the plans they start. Jidoka asks the
  forge what whoever the job acts for can read, and the plan says what it could not see.
