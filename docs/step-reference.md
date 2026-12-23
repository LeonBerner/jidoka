# Step reference

A step talks to Jidoka through three things: `jidoka` commands, `JIDOKA_*` variables, and files in the
control directory, `$JIDOKA_DIR`. You need them when you write a script or an agent prompt of your
own. The steps of the [shipped pipelines](pipelines.md#shipped-pipelines) use them already.

## Wait out a usage limit from a step

`jidoka agent` waits out the usage limit of its harness by itself. Any other step can ask for the
same wait.

1. Write the time to try again, as an RFC 3339 time, to `$JIDOKA_DIR/retry-at`.
2. Exit with status `75`.
   The job waits until that time, then resumes at this step. Status `75` with no time, or with
   a time in the past, is a plain failure.

[Usage limits](pipelines.md#usage-limits) describes the wait.

## Show live output from a command

`jidoka agent` prints one line for each message and action of an agent. To get the same lines
from another command in a `run` step, wrap the command:

```sh
jidoka agent-log -- <command>
```

[Live output from an agent](#live-output-from-an-agent) shows the lines. Output that is not the
stream of Claude Code passes through unchanged.

## Commands for steps

The shipped factory never calls the CLI of a forge, so it works on any forge that Jidoka
supports. Steps reach the forge of the job through `jidoka`, with the token of the step:

| Command | What it does |
| --- | --- |
| `jidoka checkout` | Clone `$JIDOKA_REPO` from its forge into the current directory, which must be empty. If the directory already holds a clone of `$JIDOKA_REPO`, as a warm workspace does, fetch and switch. In an [eval job](evals.md#try-a-factory-change-on-past-jobs), the clone then ends at `$JIDOKA_BASE_SHA`: the default branch, `origin/HEAD` and `$JIDOKA_BASE_BRANCH` point at it, the branch of the job stays, and no other branch, tag, reflog or object is left. It clones the [home repository](home-repository.md) too |
| `jidoka checkout --read <repository>...` | In a job whose repository is a home repository, clone the named [projects](home-repository.md#the-projects-of-a-home-repository) under `$JIDOKA_DIR`, to read, and print the path of each. It clones nothing of the repository of the job |
| `jidoka checkout --read --all` | Clone every project that the run can read, several at a time. `--max` (50) is how many there can be |
| `jidoka checkout --read <repository> --branch <branch>` | In a linked job of work that a home repository planned, clone the branch of [another linked job of the work](home-repository.md#the-other-linked-jobs-of-the-same-work) whose pull request is open. Print its path and the commit it is at |
| `jidoka check` | Run the [repository checks](merging.md#repository-checks) and write `checks.json`. It calls no forge |
| `jidoka push` | Name the [starter of the job](merging.md#who-started-the-job) as co-author on its new commits, check the change against the [push guard](merging.md#push-guard), and push the current branch to `origin`. If the branch moved during the run, [rebase the new commits and push once more](merging.md#pushes-and-failed-steps). Save `change.patch` when the guard holds the push or the forge rejects it |
| `jidoka pr open --title T --body-file F` | Open a ready pull request from the current branch into `$JIDOKA_BASE_BRANCH`, or into the default branch when that is empty, and print its URL. [Pull request body](#pull-request-body) says what it adds. If the branch already has an open pull request into that base, update its title and body. A pull request from the same branch into another base is left as it is, unless it is the one in `$JIDOKA_PR`. `--body-file -` reads the body from stdin. A refusal fails the step with the answer of the forge |
| `jidoka merge` | Comment the judgment of the merge gate and label the pull request, then give it to the control plane |

`git` works too. The credential helper of the step gives a token only for these repositories, on
their own host:

- the repository of the job
- its [home repository](home-repository.md), when it has one
- the [projects](home-repository.md#the-projects-of-a-home-repository) that a run in a home
  repository can read

It gives nothing for any other path. On GitHub, `GH_TOKEN`, `GITHUB_TOKEN` and `GH_HOST` are set,
so a factory of your own that calls `gh` keeps working.

## Pull request body

`jidoka pr open` adds these lines to the body that a step gives it:

- **Issue.** If `$JIDOKA_ISSUE` is set and the body does not close that issue yet, it adds a
  `Closes #12` line, or `Fixes ENG-123` for Linear. The issue then shows the pull request, and
  closes when it merges.
- **Other base branch.** GitHub ignores a closing keyword in a pull request into a
  `$JIDOKA_BASE_BRANCH` that is not the default branch. There, an issue on the forge gets
  `Part of #12` instead.
- **Part of a larger piece of work.** If `$JIDOKA_PART_OF` names an issue, the line is
  `Part of acme/home#12`. A closing keyword before that issue in the body becomes `Part of` too.
  See [Work across repositories](linked-jobs.md#work-across-repositories-as-one-piece-of-work).
- **Parent job.** If `$JIDOKA_PARENT_JOB_URL` is set, the last line of the body links the job that
  started this one.
- **Route.** The body ends with the route from `route.json`, if there is one, after the
  screenshots that it lists. See [Control files](#control-files).
- **Job.** Then comes a line that names the job and the
  [starter of the job](merging.md#who-started-the-job). If `$JIDOKA_JOB_URL` is set, the line links
  the job. A new pull request is assigned to the starter. The pull request of an eval job has no
  such line.

## Variables

| Variable | Value |
| --- | --- |
| `JIDOKA_REPO` | The repository of the job: `owner/name` on GitHub, `host/owner/name` on any other forge |
| `JIDOKA_FORGE_HOST` | The host of the forge of the job, such as `github.com` |
| `JIDOKA_FORGE_KIND` | The kind of forge: `github` or `forgejo` |
| `JIDOKA_FORGE_API_URL` | The API root of the forge, on [Forgejo](forgejo.md) |
| `JIDOKA_FORGE_TOKEN` | The token of the step for the repository of the job, for `jidoka` and `git`. An agent gets the token that only reads here |
| `JIDOKA_FORGE_AGENT_TOKEN` | The token that only reads the repository of the job. `jidoka agent` gives it to its agent in place of `JIDOKA_FORGE_TOKEN`, `GH_TOKEN` and `GITHUB_TOKEN`. Unset when the forge cannot make one, and in an `agent:` step, which already has it in their place |
| `JIDOKA_HOME_REPO` | The [home repository](home-repository.md) of the project. Unset, like the next two, when it has none, and in a merge gate run |
| `JIDOKA_HOME_REPO_DIR` | Where `jidoka checkout` clones it, to read |
| `JIDOKA_HOME_REPO_SHA` | The commit that it is cloned at |
| `JIDOKA_READ_REPOS` | The [projects](home-repository.md#the-projects-of-a-home-repository) that the run can read, with a space between them. Set in a job whose repository is a home repository, and in a [linked job of work that one planned](home-repository.md#the-other-linked-jobs-of-the-same-work). Unset when there are none |
| `JIDOKA_UNREADABLE_REPOS` | The projects that are left out of `JIDOKA_READ_REPOS`, because the person the job acts for cannot read them, or Jidoka got no token for them |
| `JIDOKA_SIBLINGS` | In a linked job of work that a home repository planned, the [other linked jobs of the work](home-repository.md#the-other-linked-jobs-of-the-same-work) as a JSON list: `job_id`, `repository`, `title`, `state`, `pull_request`, `pull_request_state`, and `branch` while the pull request is open. Empty when there are none |
| `JIDOKA_FORGE_READ_TOKEN_<N>` | The token for each other repository that the run can read, counted from 0, for the credential helper of `git` |
| `JIDOKA_BRANCH` | `jidoka/<job id>`, the branch for the work of the job |
| `JIDOKA_BASE_BRANCH` | The optional base branch of the job, such as `develop` or `release/1.2`. Empty when the job targets the default branch of the repository |
| `JIDOKA_BASE_REF` | `$JIDOKA_BASE_SHA` when it is set, else `origin/<base_branch>` when `base_branch` is set, else `origin/HEAD` |
| `JIDOKA_BASE_SHA` | The commit that an [eval job](evals.md#try-a-factory-change-on-past-jobs) starts from. Set only on eval jobs. `jidoka checkout` ends the clone there. A checkout script branches from it and fetches nothing later, as the shipped `checkout.sh` does |
| `JIDOKA_START_SHA` | The commit that the branch of a [forked job](run-api.md#fork-a-job) starts from. Set only on forked jobs. A checkout script makes the new branch there, as the shipped `checkout.sh` does. `JIDOKA_BASE_REF` stays the base branch, so the diff of the job shows only its own change |
| `JIDOKA_HEAD_SHA` | The head of the pull request that a [merge gate run](merging.md#merge-gate) judges. Set only in that run. A checkout script switches the branch of the job to it, as the shipped `checkout.sh` does |
| `JIDOKA_PR` | The number of the pull request that the job recorded. Not set while the job has none. `jidoka pr open` and `jidoka merge` keep to that pull request after a person changes its base |
| `JIDOKA_REPLAY_PR` | The number of the merged pull request of the job that an eval job replays. Set only in the merge gate run of the eval job. `jidoka holdout` fetches its [held-out tests](evals.md#held-out-tests) from it |
| `JIDOKA_JOB_ID` | The ID of the job |
| `JIDOKA_JOB_URL` | The page of the job, when `server.public_url` is set. Not set for an [eval job](evals.md). `jidoka pr open` reads it |
| `JIDOKA_ISSUE` | The issue that the job works on, as its pull request names it. See [Issue forms](#issue-forms). `jidoka pr open` reads it |
| `JIDOKA_STARTED_BY` | The login, on the forge of the repository, of the [starter of the job](merging.md#who-started-the-job). Unset, like the next two, when nobody is named. `jidoka push` and `jidoka pr open` read them |
| `JIDOKA_STARTED_BY_EMAIL` | The no-reply address of the forge for that account |
| `JIDOKA_STARTED_FROM` | How the starter started the job, such as `from the web app` or `with an automation` |
| `JIDOKA_PIPELINE` | The name of the pipeline |
| `JIDOKA_DIR` | The control directory, outside the workspace |
| `JIDOKA_INPUT_<NAME>` | The value of each declared input, with `<NAME>` in upper case, such as `JIDOKA_INPUT_ENVIRONMENT` |
| `JIDOKA_PARENT_JOB_ID` | The ID of the parent job, when a `trigger` step or `on_merge` started the job |
| `JIDOKA_PARENT_JOB_URL` | The page of the parent job, when the job has a parent and `server.public_url` is set. `jidoka pr open` reads it |
| `JIDOKA_PART_OF` | The issue that the work of the job is one part of, in the forms of `JIDOKA_ISSUE`. See [Issue forms](#issue-forms). `jidoka pr open` reads it |
| `JIDOKA_MERGE_SHA` | The merge commit on the base branch, when `on_merge` started the job |
| `JIDOKA_HARNESS` | The harness for the step, when the pipeline or the step sets one. `jidoka agent` reads it |
| `JIDOKA_MODEL` | The model for the step, when the pipeline or the step sets one. `jidoka agent` reads it |
| `JIDOKA_EFFORT` | The effort for the step, set and read the same way |
| `JIDOKA_ADVISOR` | The advisor for the step, set and read the same way |
| `JIDOKA_PUSH_GUARD` | The [push guard](merging.md#push-guard) of the pipeline as JSON, for `jidoka push` |
| `JIDOKA_PRICES` | The [prices](budgets.md#prices) of the factory as JSON, or empty when it has none, for `jidoka agent` |
| `JIDOKA_BUDGET` | What the step can still spend as JSON, such as `{"tokens":400000}`, for `jidoka agent`. Unset when no [budget](budgets.md) caps it |
| `JIDOKA_SECRET_NAMES` | The names in the `env` list of the runner, with a comma between them. `jidoka push` holds a change that carries the value of one |
| `JIDOKA_PUSH_ALLOWED_BY` | Who allowed the held push. Set only on the step that the job resumes from |
| `JIDOKA_AUTO_MERGE` | `"true"` or `"false"`, from the `auto_merge` of the project when the run starts. Always `"false"` on an eval job |
| `GH_TOKEN`, `GITHUB_TOKEN`, `GH_HOST` | On GitHub only: the same token and host, for `gh` |
| `GIT_AUTHOR_*`, `GIT_COMMITTER_*` | The name and email of the bot |

A step also gets the variables in the `env` list of the runner. See
[Runners](runners.md#what-a-local-step-gets).

The prompt is the request of the job. It is on stdin and in `$JIDOKA_DIR/prompt.md`. A step does
not have to read it.

### Issue forms

`JIDOKA_ISSUE` and `JIDOKA_PART_OF` name an issue in one of these forms:

| Form | Issue |
| --- | --- |
| `#12` | An issue of the repository of the job, from [GitHub Issues](github-issues.md), [Forgejo](forgejo.md) or a job with an `issue_number` |
| `owner/repo#12` | An issue of another repository |
| `ENG-123` | The identifier of an issue from [Linear](linear.md) |

`JIDOKA_ISSUE` is unset in these jobs:

- a job from a prompt, a schedule or a trigger
- a job whose pipeline starts linked jobs from a file, which gets `JIDOKA_PART_OF` in its place
- an eval job

`JIDOKA_PART_OF` is the issue of the job that planned a linked job. In a planning job, it is the
issue of that job, which then has no `JIDOKA_ISSUE`. It is unset when the repository of the job is
public and the repository of the planning job is not.

## Control files

Steps talk to Jidoka through files in `$JIDOKA_DIR`. The directory is outside the workspace, so a
commit never picks them up. Each file must be a regular file of at most 64 KiB.

| File | Effect |
| --- | --- |
| `result.md` | When every step passes, its text is the result of the job. Without it, the result is "Every step passed." |
| `assumptions.md` | The choices that the agent made with nobody to ask. The publish step adds the list to the pull request under **Assumptions** |
| `route.json` | How an agent did its step. See [Route](#route). `jidoka pr open` adds it to the body of the pull request as a **Route** section. The runner reports it when the run ends, and the job page shows it on the **Route** tab of the agent steps of the run, without the screens. A file that breaks the rules, has another field, or names a playbook or principle that Jidoka does not ship shows in the body as not valid. The pull request still opens |
| `review.json` | What a review step found: its `verdict`, a `summary` and its `findings`. The runner reads it after each step and reports each review when the run ends, for the [reviews of later runs](pr-steward.md#repeat-reviews) |
| `score.json` | How good a merged change is: a `score`, a whole number from 1 to 5, and a short `summary`. The control plane keeps it when `on_merge` started the job. The change that it scores, and that job, stay as they are. A file that is not valid gives no score, and the job goes on |
| `first-review.json` | The review that `scripts/revise.sh` set aside, with what the reviser did about each finding |
| `screenshots/` | The PNG screenshots that `route.json` lists, named like `jobs-board-light.png`. At most 10 screens, and 5 MiB a file. See [Screenshots](#screenshots) |
| `lessons-groups.json` | The groups of a [lessons pass](lessons.md): a JSON array. Each entry has the `lesson` it adds to, or none, a one-line `statement`, its `change` (`rule`, `skill`, `check`, `sharpen` or `remove`), the IDs of its `evidence`, and whether the factory has it `stated`. A run that succeeds reports it to the control plane |
| `lessons-plan.md` | What `jidoka lessons plan` asks the lessons-write agent to change: each lesson, its kind, its folder and its evidence. It is there only when a lesson qualified |
| `push-held.json` | What the [push guard](merging.md#push-guard) found, from `jidoka push`, when it held the push. When the step fails, the job shows as **Push held** |
| `retry-at` | When to try again, an RFC 3339 time, from a step that exits with status `75` because a [usage limit](pipelines.md#usage-limits) stopped it. The job waits until then and resumes at that step |
| `checks.json` | What `jidoka check` found. See [Checks file](#checks-file). The `fix-checks` agent reads it |
| `verify.json` | What `jidoka verify` found: `head`, the commit that it ran on, and `checks`. Each check is a [formal check](merging.md#formal-checks) that the change touches, with its `name`, its `result` (`pass`, `fail` or `drift`) and a `detail` that says why it failed or drifted. `jidoka merge` leaves the pull request open unless every check passed at its head |
| `jobs.json` | The linked jobs that a [trigger step with `from`](linked-jobs.md#start-linked-jobs-from-a-file) starts, usually from a planning step. Each entry is a [linked job entry](linked-jobs.md#linked-job-entries) |
| `holdout.json` | What `jidoka holdout` found in the merge gate run of an eval job: the `pull_request` that its [held-out tests](evals.md#held-out-tests) came from, the `files`, the `command`, its `exit_code`, whether it `passed`, and the end of its `output`. The run reports it, and the eval report and comparison read it |

### Route

`route.json` has these fields:

| Field | Value |
| --- | --- |
| `playbook` | The file name of a playbook in `skills/core/playbooks` |
| `reason` | One sentence on why the playbook fit |
| `principles` | File names from `skills/core/references/principles` |
| `checks` | The commands that the agent ran |
| `screens` | Each screen that the change touched: its `name`, and the file names of its `light` and `dark` screenshots in `screenshots/`. Optionally, its `before_light` and `before_dark` screenshots, both or neither, taken at the commit that the change starts from. A screen without them is new |

### Screenshots

`jidoka pr open` force-pushes the screenshots as one commit to the ref
`refs/jidoka/screenshots/<job id>`. The commit holds only the screenshots and a `screens.json` that
lists them. Its message has `[skip ci]`.

- The pull request shows them in a **Screenshots** section before the route, by their URL on the
  forge. Each screen shows in light and dark, with its "before" beside its "after". A screen with
  no "before" shows **New screen**.
- A screen listed without a "before" keeps the "before" that the ref held for a screen with the
  same name. A later run of the job does not have to take it again.
- A reader who can read the repository sees them.
- If the screenshots cannot be pushed, the section shows the reason, and the pull request still
  opens. A "before" that is missing or not valid shows its reason in its place, beside the "after".
- The ref is not a branch, so it stays out of the branch list and out of default clones. Nothing
  deletes it, so the images still show after the pull request merges.

### Checks file

`checks.json` has `head`, the commit that `jidoka check` ran on, and `checks`. Each check is a
[repository check](merging.md#repository-checks) with these fields:

| Field | Value |
| --- | --- |
| `name` | The name of the check |
| `command` | The command that it ran |
| `result` | `pass` or `fail` |
| `exit_code` | The exit code, or `-1` when the check was stopped or could not run |
| `output` | The end of what it printed, with the secrets that Jidoka knows masked |
| `output_cut` | `true` when the start of the output is missing |

Each check keeps at most 16 KiB of output. A check keeps less when the file would be over 64 KiB,
and the passing checks lose theirs first.

## How it works

### Factory files on the runner

Each run carries the `agents/`, `prompts/`, `scripts/` and `skills/` of the factory to the runner,
so they work on any runner, local or Kubernetes. The runner writes them under `$JIDOKA_DIR`.
`$JIDOKA_DIR/scripts` is first on `PATH` after `jidoka` itself, so a step runs a script by its
file name. Nothing that a step writes can stand in for `jidoka`. Under the
[local sandbox](sandbox.md), steps can read these files but not change them.

### Live output from an agent

`jidoka agent` turns the event stream of each harness into one line for each message or action, as
it happens:

```
Claude Code started with <model>
▸ Read internal/server.go
▸ Run go test ./...
Finished after 12 turns in 3m10s, $0.42
```

- Lines that start with `▸` are actions. The job page shows the latest one as the current action
  of a `running` job.
- Through ACP, the last line reads `Finished in 3m10s, $0.42`, because ACP counts no turns. It reads
  `Finished in 3m10s, cost unknown` when the agent reported no cost. When the turn fails, the step
  log ends with what the adapter wrote to stderr.
- An agent with no `model:` shows the model that its harness said it started with.

`jidoka agent` also records the tokens and cost that the agent reports, so the job page and the
Dashboard can count them. Codex and agy report tokens but no cost. An
[`acp` agent](agents-and-skills.md#run-any-agent-that-speaks-acp) can report neither. `jidoka agent` prices the
tokens of such an agent from [`prices.yaml`](budgets.md#prices), if it has a price for the model.
If not, its step shows the cost as not reported, and a total that leaves it out ends in `+`.
