# 0026: One repository per job, and a home repository for what projects share

*   **Status:** Accepted. Amends [0014](0014-pipelines-stay-a-straight-list.md) on one point: a
    trigger can choose its linked jobs at run time.
*   **Date:** 2026-12-17
*   **Epic:** [#501](https://github.com/LeonBerner/jidoka/issues/501), issue [#502](https://github.com/LeonBerner/jidoka/issues/502)

## Context

Some teams keep a [home repository](https://www.aihero.dev/the-home-repo-pattern). Its
`AGENTS.md`, skills and docs serve several other repositories, and it points to each of them.
People start their agents there. Two things do not work in Jidoka today:

- A job in one project never sees the home repository, so it cannot follow rules that are written
  only there.
- A job in the home repository cannot change the others. A job has one repository, one branch and
  at most one pull request. Its token and its credential helper reach that repository alone. A
  `trigger:` step starts linked jobs only in the parent's own repository, with the parent's
  prompt.

## Options

| | Linked jobs, one repository each (chosen) | One job with several repositories |
| --- | --- | --- |
| A change across four repositories | One job that plans and up to four that change, each with its own pull request | One job with four branches and four pull requests |
| `jobs.Decide`, the event log, the merge gate, PR Steward, checkpoints, evals, the job page | No change: each job has one of everything | A list in place of one value in each |
| Some pull requests merged and others not | Each job ends by itself | Needs a new state, and an answer for what a retry does |
| What a run can write to | Its own repository | Every repository of the job |

| | The operator's configuration (chosen) | The pointers in the home repository's `AGENTS.md` |
| --- | --- | --- |
| What it is | A setting Jidoka checks when it loads | Prose, written for people and agents |
| Who can widen what a run's tokens reach | The operator, and an admin for projects added in the web app | Anyone whose pull request merges in the home repository |

## Decision

- **A job keeps one repository.** Work across repositories is linked jobs. One job in the home
  repository plans. Each project that changes gets a linked job with its own branch, pull
  request, checks, merge gate and PR Steward.
- **The operator names a project's home repository**, with `home` under `projects` in
  `config.yaml`. An admin does it in Settings for a project added in the web app, as with the
  project cap. Nothing that a job reads can choose or change it.
- **A home repository is a project, and has no home repository itself.** A project has at most
  one, so what a run can reach is one step away and never a chain. `config.CheckHomes` is the one
  check. It runs when `config.yaml` loads, when it reloads and when Settings changes.
- **Other repositories are read-only.** A run can get clones of other repositories, with tokens
  that can only read them. It writes to its own repository and nothing else.
- **A step can choose its linked jobs at run time.** A `trigger:` step can read them from a file
  that an earlier step wrote. The pipeline still says which pipelines they can use and how many
  there can be. The control plane accepts only the parent's own repository and the projects that
  name it as their home repository. When it refuses one, it starts none.

The last point changes one consequence of ADR 0014, that "a pipeline cannot decide at run time
whether to trigger". That record lists "a trigger that must depend on what a step found" as a
reason to reopen it. This is such a trigger: only the planning agent knows which repositories a
request touches.

The rest of ADR 0014 stands. Pipelines stay a straight list with no `if:`, no parallel steps and
no graph, and a parent never waits for its linked jobs.

## Alternatives considered

- **Read the list of projects from the home repository.** A file there could name them in a form
  that Jidoka can check. A merged pull request could then still widen what every later run
  reaches.

- **Let `config.yaml` name a home repository that was only added in the web app.** `LoadConfig`
  does not read the database, so `jidoka factory check` and the control plane would disagree on
  which files load. The file names only repositories that it lists.
- **Ignore a home repository in Settings that `config.yaml` no longer fits.** Jobs would run
  without the shared rules and look like jobs that ignored them. Instead, a start and a reload fail
  and say which project the problem is about.
- **Copy the shared skills and docs into every project.** The copies drift, and each change to one
  becomes a pull request in every repository.

## Consequences

- A change across repositories does not merge at once. Each pull request merges by itself, so
  each must be safe alone or wait for another.
- One piece of work is several jobs. The parent's page has to show them together.
- An operator lists each project of a home repository, even though its `AGENTS.md` already points
  to them.

- A job that reads a private home repository can quote it in a public project's pull request. The
  operator opts each project in, and Jidoka has to warn about that pair.
- `config.yaml` can stop loading because of what Settings holds. To fix it, list the repository
  again, or remove its own `home`.
- This record settles the design. `home` is the first part, and the parts of the epic that read it
  and start the linked jobs follow.
