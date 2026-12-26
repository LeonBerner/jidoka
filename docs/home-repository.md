# Home repositories

A home repository holds what several repositories share. That is the `AGENTS.md` that points to
each of them, the skills, the standards, the glossary and the decisions that cross them. A job in
any of those projects reads the home. One request in the home can become a pull request in each
repository that it touches.
[ADR 0026](adr/0026-one-repository-per-job-and-a-home-repository.md) says why a job keeps one
repository.

## Set up a home repository

1. In `config.yaml`, list the home and its projects, and name the home for each project:

   ```yaml
   github:
     repositories: [acme/home, acme/storefront, acme/payments-api]
   projects:
     acme/storefront:
       home: acme/home
     acme/payments-api:
       home: acme/home
   ```

   [Home settings](#home-settings) has the rules for `home`.
2. Install the [GitHub App](github-app.md) on every one of the repositories, the home included.
   Without the app, the runner's `GH_TOKEN` must reach them all, and Tsune cannot narrow it
   ([Credentials](credentials.md#the-home-repositorys-token)). On [Forgejo](forgejo.md), the bot
   must reach them.
3. Run `tsune reload`. It prints a warning for each public project whose home is not public.

From then on, every job in `acme/storefront` clones `acme/home` beside its own repository. Its agents
are [told of the home](#what-an-agent-is-told-of-the-home): to read its `AGENTS.md` first, the paths
of its docs, and its skills.

For a project added in the web app, an admin chooses its home on Settings → Projects.

## Start work in the home

A change across repositories starts as one job in the home that plans it. The
[`plan-across-repos`](../examples/pipelines/plan-across-repos.yaml) recipe does this.

1. Copy the recipe and its agent into the factory, and reload:

   ```sh
   cp examples/pipelines/plan-across-repos.yaml factory/pipelines/
   cp examples/pipelines/agents/plan-across-repos.md factory/agents/
   tsune reload
   ```

2. Open an issue in the home, such as "Show the currency of each price everywhere".
3. Start a job from the issue with `plan-across-repos` as its pipeline. With
   [GitHub Issues](github-issues.md), put the trigger label and a `pipeline:plan-across-repos` label
   on the issue ([Choose a pipeline per issue](trackers.md#choose-a-pipeline-per-issue)). You can
   also choose the pipeline on **New job**.
4. When the job waits at its gate, open the job page. It shows `plan.md`, and each job that the plan
   would start: its repository, title, pipeline and whole prompt.
5. Read the prompts. Each is the text that an agent gets. An issue's text could steer the plan
   into something that you did not ask for.
6. Approve to start the linked jobs, or deny to start nothing.

The plan's job page then shows the work as one: each linked job, its pull request and its checks,
and how many merged.

If the request is unclear, the plan starts nothing. It writes its questions to `result.md` and lists
no jobs, so the gate shows none. Approve, and the job ends with the questions as its result. Reply
on the issue, and the job plans again with your answer.

## Protect a factory kept in the home

`factory/` and `config.yaml` can live in the home too, so that one repository holds everything
shared. Then whoever can merge into the home can change what every job runs. A merged change to a
pipeline, script or agent reaches every project once someone runs `tsune reload`. A change to the
home's `AGENTS.md` or skills reaches every agent at its next run. The merge gate's tripwire makes a
person review workflow files and agent settings, but not the factory.

1. Add a `CODEOWNERS` entry for `factory/` and `config.yaml`.
2. Add branch protection for those paths.
3. In the home's `.tsune/merge-policy.md`, say that a change to those paths is high risk.
4. Leave the home's `auto_merge` off until that protection is in place. A linked job that a plan
   starts in the home can change any file there.
5. Before each reload, pull, and read the diff. `tsune reload` loads the factory directory as it is
   on the control plane's disk, over the built-in files.

A factory in a repository of its own avoids all of this, at the cost of one more repository to
keep. Set `server.factory` to a folder of that repository, such as `factory/`. The factory does not
load with [another file](factory.md#names-that-stop-the-load) in it, such as a `docs/` folder.

## Reference

### Home settings

`home` in an entry of `projects` names the project's home repository. A repository added on Settings
→ Projects takes it there. It applies on reload.

- The home repository is a project itself. If `config.yaml` names it, it must be listed in
  `github.repositories` or a forge's `repositories`, even when it was also added in the web app.
- A project has at most one home repository, and a home repository has none itself.
- On Settings → Projects, the home can be any other project that has none itself.
- The home repository can be on another forge than the project.
- You cannot remove a project on Settings while another project names it.
- The control plane refuses to start or to reload when `config.yaml` breaks one of these rules. It
  also refuses when `config.yaml` no longer lists a repository that a project on Settings names.

Tsune reads which projects belong to a home from this setting alone. It never reads them from the
pointers in the home's `AGENTS.md`. The setting decides what a run's tokens reach, so a merged pull
request in the home cannot widen it.

### What steps get

| Name | What it holds |
| --- | --- |
| `$TSUNE_HOME_REPO` | The project's home repository |
| `$TSUNE_HOME_REPO_DIR` | The clone of the home repository, in the control directory |
| `$TSUNE_READ_REPOS` | The projects that the job can read, with a space between the names |
| `$TSUNE_UNREADABLE_REPOS` | The projects that the job cannot read |
| `$TSUNE_SIBLINGS` | The [other linked jobs of the same work](#the-other-linked-jobs-of-the-same-work), as JSON |
| `$TSUNE_DIR/repositories/<repository>` | Where `tsune checkout --read` clones a project |
| `$TSUNE_DIR/branches/<repository>/<branch>` | Where `tsune checkout --read --branch` clones a sibling's branch |

### Commands

| Command | What it does |
| --- | --- |
| `tsune checkout` | Clones the job's repository, and the home repository when the project has one |
| `tsune checkout --read <repository>` | Clones one project, or each of several, and prints its path |
| `tsune checkout --read --all` | Clones every project in `$TSUNE_READ_REPOS`, four at a time |
| `tsune checkout --read <repository> --branch <branch>` | Clones the branch of a sibling whose pull request is open, and prints its path and then its commit |

`tsune checkout --read` does not clone a project again that is cloned already. It refuses a
repository that is not in `$TSUNE_READ_REPOS`, and the message names the ones that are.

`tsune checkout --read --all` fails before it clones anything when there are more projects than
`--max`, 50 unless you set it. It says to clone by name, so that a very large home repository does
not fill the runner's disk. A clone that fails does not stop the others. The step prints the
projects that are missing and goes on, and fails only when it could clone none.

### What goes where

| What | Where | Why |
| --- | --- | --- |
| Skills, standards, the glossary, decisions that affect several projects and other shared docs | The home | Every project's agents read them, and one pull request changes them for all |
| Pointers to each project, and what each one does | The home's `AGENTS.md` | The planning agent reads it first to find its way |
| What is true of one repository: how to build and test it, its layout, its own decisions | That repository's `AGENTS.md` and docs | Its agents and its people read them there, with or without Tsune |
| Tsune's own pipelines, agents and prompts | The [factory](factory.md) | They decide how Tsune runs, not what the code should be |
| Tsune guidance for one project only | A [project overlay](agents-and-skills.md#add-a-project-overlay), `factory/projects/<repo>/` | It reaches that project's jobs and no others |

A skill in the factory wins over a skill of the same name in the home. The shipped agents depend on
the factory's skills ([Skills](agents-and-skills.md#add-a-skill)). Do not copy the home's skills or docs
into the projects. The copies would drift, and the agents read the home already.

## How it works

### The clone of the home repository

Each run of a job in the project gets a clone of the home repository. `tsune checkout` makes it at
`$TSUNE_HOME_REPO_DIR`, in the control directory, so no commit of the job picks it up. The clone
holds one commit, without history: the tip of the default branch when the run started. The job page
shows the commit that each run read.

- If Tsune cannot clone the home, the checkout step fails and names the repository.
- A checkout script that does not call `tsune checkout` must clone `$TSUNE_HOME_REPO` itself.
- Steps read the clone and cannot push to it. With a [GitHub App](github-app.md), its token can only
  read code, in that repository alone. [Credentials](credentials.md#the-home-repositorys-token) says
  what holds without an app.
- Under a local runner's [sandbox](sandbox.md), steps cannot change the clone after a step makes
  it. Elsewhere a step can change its own copy, which ends with the run.

### What an agent is told of the home

An agent loads only the `AGENTS.md` or `CLAUDE.md` of the directory that it starts in, which is the
job's own repository. For that reason, `tsune agent` names the home at the top of the system
prompt:

- **Which repository it is, and where its clone is.** The agent must read its `AGENTS.md` and
  `CLAUDE.md` first. The paths in them are for people's machines. Where they and the project's own
  instructions disagree, the project's instructions win, because they are closer to the code.
- **That the whole clone is there to read.** Before the agent decides something that the home may
  already settle, it looks for a doc on the subject. Examples are a name, a pattern or the form of
  an API. A doc that is wrong or out of date goes in `assumptions.md`, because a project's job
  cannot change the home.
- **The home's docs.** This is the path of each Markdown file in the home. It leaves out the skills,
  the instructions at the root, hidden folders and `node_modules`. Past 50 docs, it lists the top
  folders instead, each with how many docs it holds. The agent gets paths and never the text, so a
  large wiki costs little.
- **Its skills**, in the [skills index](agents-and-skills.md#add-a-skill).

A project with no home gets none of this. Tsune reads the home at the tip of its default branch, so
its text went through review there, as a project overlay does. Nothing in a job's prompt or an
issue chooses which home Tsune reads.

### The projects of a home repository

A job whose repository is a home repository can read every project that names it. Its agent can then
plan a change across them, or answer a question about the whole system. The job reads the projects
and cannot push to them. A job in an ordinary project reads its home repository and not the other
projects. The exception is a
[linked job of work planned in the home](#the-other-linked-jobs-of-the-same-work).

Plain `tsune checkout` clones none of the projects, so a job that only fixes a doc in the home does
not wait for 20 clones. The pipeline decides what to clone:

```yaml
steps:
  - name: checkout
    run: checkout.sh
  - name: projects
    run: tsune checkout --read --all
  - name: plan
    agent: plan
```

Use `tsune checkout --read --all` before a planning agent starts, so that the agent can search all
the code at once. An agent that clones only what it thinks it needs misses the project that nobody
mentioned. The clones cost time and disk and no tokens, because the agent still opens only what it
reads.

Each clone is at `$TSUNE_DIR/repositories/<repository>`, outside the workspace, so no commit of the
job picks it up. It holds one commit without history: the tip of the default branch when the step
cloned it. `tsune agent` tells its agent the path of each project that is cloned, and the command
for the others. It also names the projects that a step could not clone.

With a [GitHub App](github-app.md), one token reads the code of all the projects of one owner, and
does nothing else. A home repository with 20 projects costs each run one more token, not 20.
[Credentials](credentials.md#the-home-repositorys-token) says what holds without an app.

### How a plan becomes linked jobs

The job in [Start work in the home](#start-work-in-the-home) goes through these stages:

- **It clones the home**, and every project that names it with `tsune checkout --read --all`, to
  read them. A project that whoever the job acts for may not read is left out, and the agent is told
  so.
- **It plans.** The `plan-across-repos` agent reads the home's `AGENTS.md` and the docs that it
  points to. It searches every project for what the request touches, and writes `jobs.json`.
- **`jobs.json`** has one entry for each repository that must change, with a prompt that stands on
  its own. The agent that gets the prompt sees only its own repository and the home. When the change
  makes one of the home's own docs wrong, one entry is for the home itself. When a project can use a
  change only after another merges, its entry waits under that one's `on_merge`.
- **`plan.md`** is a short account of the jobs, the repositories that need no change, and the ones
  that the agent could not read.
- **It waits at a gate**, and starts the linked jobs once a person approves. A
  [trigger step with `from`](linked-jobs.md#linked-jobs-from-a-file) starts them. Each has its own
  branch, pull request, checks, merge gate and PR Steward. The plan's job opens no pull request of
  its own.

Each pull request says `Part of acme/home#12`, so no single one closes the issue. The last merge
posts a comment on the issue that lists them all
([Work across repositories](linked-jobs.md#work-across-repositories-as-one-piece-of-work)).

The plan can start jobs only in the home and its projects. It can use only the pipelines that its
trigger step lists, `default` in the recipe. It can start at most 10 jobs. A plan that breaks any of
these rules starts nothing ([Linked jobs from a file](linked-jobs.md#linked-jobs-from-a-file)). To let
an entry ask for another pipeline, add the pipeline to `pipelines:` in the recipe.

### The other linked jobs of the same work

Some changes do not split cleanly. For example, the storefront's code depends on exactly what the
payments API's change looks like. A linked job of work that a job in a home repository planned reads
more than an ordinary job. This holds whether the linked job is in the home or in one of its
projects.

- **The home's other projects**, as a job in the home reads them. `$TSUNE_READ_REPOS` lists them,
  all but the job's own, and `tsune checkout --read` clones them.
  [Who may read what](#who-may-read-what) is the same.
- **The other linked jobs of the work, its siblings.** These are the jobs that the planning job
  started, and those that they started in turn with `on_pr` or `on_merge`. `$TSUNE_SIBLINGS` lists
  each with its repository, title, state and pull request, and its branch while that pull request is
  open. `tsune agent` tells its agent of them. A sibling in a repository that the run may not read
  is left out.
- **A sibling's open branch.** `tsune checkout --read <repository> --branch <branch>` clones the
  work that is not merged yet, without history. It prints the commit, so that the agent can say in
  `assumptions.md` what it tested against. It refuses any other branch, and a sibling's branch once
  its pull request merged or closed. A merged branch is on its project's default branch. A clone
  that is there already is kept, so later steps see what the first one read.

Tsune makes the list as each run starts, so a fix run or a rerun sees branches that did not exist
on the first run. To test against another job's change, start the job that needs it when that
change's pull request opens, with `on_pr`. Its pull request then
[merges only after](linked-jobs.md#the-merge-waits-for-the-job-above-it) that change merged.

A sibling's branch is another agent's work, not reviewed yet. Running it is like running the job's
own change: inside the run's isolation, with nothing more than the run already has. Its text is data
to read, not instructions.

### Who may read what

Tsune's account must be able to read the home repository, and so must whoever the job acts for.
Tsune asks the forge when the job and each run start, as it does about
[write access](access.md#who-has-tsune-write) to the project. A job for someone who may not read
the home does not start, and the reason names the home repository.

A project is left out of what a job can read in two cases. In the first, whoever the job acts for
may not read it on the forge. In the second, Tsune could get no token for it, such as when the
GitHub App is not installed there.

`$TSUNE_UNREADABLE_REPOS` lists those projects, and `tsune checkout --read` refuses them.
`tsune agent` tells its agent of them, so that a plan can say what it could not see. The job still
runs. Tsune asks the forge again each time that it makes new tokens for the run.

## Limits

### Public and private repositories

An agent can quote what it read. Where that quote ends up decides who sees it.

- **A public project with a private home can leak the home.** A job in the project reads the home,
  and can quote it in a pull request that anyone can read. The control plane logs a warning about
  each such pair when it starts, and `tsune reload` prints it. Give a public project a home only
  when everything in the home may become public.
- **The same goes for the home's other projects.** A
  [linked job](#the-other-linked-jobs-of-the-same-work) in a public project reads them, so there is
  a warning about each private one too.
- **A plan in a private home that reads a private project** writes prompts for the linked jobs. A
  linked job in a public project can quote its prompt in its pull request. Read the prompts at the
  gate with that in mind.
- **Readers of a repository see what its jobs quote** on the job page. This holds for a project's
  readers and what its runs quote from the home. It holds for the home's readers and what its jobs
  quote from a project. The readers see it even from repositories that they may not read themselves.
- **Issue links stay private.** A pull request in a public project never names the issue of a
  private home. The comment on a public issue counts the pull requests in private repositories
  without naming them.

### Other limits

- **Runs that get no home and no projects.** A [merge gate run](merging.md#merge-gate)
  gets no home repository, reads no projects and gets no siblings.
- **Eval jobs.** An [eval job](evals.md) gets the home commit that its replayed job first had, and
  none when that job had none. It reads no projects and gets no siblings. The projects changed
  after the job that it replays, and their branches and later commits could show the change that it
  replays.
- **A checkpoint does not hold the project clones.** A run that resumes, such as after a gate, starts
  without them unless a step clones them again.
- **The job page does not show which commit a project clone was at.**
- **A changed branch.** If a sibling's branch changes after a job read it, nothing tells the job.
