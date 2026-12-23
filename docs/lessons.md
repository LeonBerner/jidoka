# Lessons from corrections

The **lessons pass** turns what people teach the agents into changes to the factory. People
sometimes correct the agents the same way on several merged jobs. The pass then proposes what they
taught as one pull request on the factory's own repository. A person decides. The `lessons` pipeline
has no merge step, so its pull request never merges by itself. Nothing in it reaches an agent until
a person merges it.

## Run the lessons pass

Run the pass with an [automation](automations.md) on the repository that holds `config.yaml` and
`factory/`.

1. Add that repository as a project, if it is not one yet.
2. Copy [`examples/automations/lessons.md`](../examples/automations/lessons.md) to
   `factory/automations/lessons.md`. It runs the pass every Monday:

   ```markdown
   ---
   schedule: "0 6 * * 1"
   timezone: UTC
   repo: acme/jidoka-config
   pipeline: lessons
   ---
   Learn from the corrections people made on merged jobs since the last pass.
   ```

3. Set `repo` to the repository that holds `config.yaml` and `factory/`.
4. Run `jidoka reload`.

## Review a lessons pull request

1. Read each lesson's one-line statement in the pull request's body.
2. Read the evidence under it. Each piece links to its source and to its job's pull request.
3. Merge the pull request to teach the lessons to the agents, or close it to reject them.
4. To check a removal of rules, run an [eval](evals.md) of the merged pull request.

## Pipeline inputs

| Input | What it sets | Default |
| --- | --- | --- |
| `threshold` | How many jobs a lesson's evidence must come from before the pass proposes it | `3` |
| `min_merged_jobs` | How many merged jobs from the last 90 days the passes must read before any lesson qualifies | `10` |

## Steps of the pipeline

| Step | What it does |
| --- | --- |
| `group` | `agents/lessons-group.md` groups the evidence into lessons in `lessons-groups.json`, and says which ones the factory, or the project's overlay, already states |
| `plan` | `jidoka lessons plan` decides, in code, which lessons qualify and writes `lessons-plan.md` for the next agent, or says in `result.md` that none did |
| `write` | `scripts/lessons-write.sh` runs `agents/lessons-write.md` when a lesson qualified, commits what it changed under `factory/` and pushes |
| `propose` | `jidoka lessons pr` opens the pull request, with a title and body Jidoka writes from the plan, and refuses a branch that changes anything outside `factory/` |

## Lesson states

| State | When |
| --- | --- |
| Candidate | The lesson does not qualify yet, or the last pass ended without a pull request |
| Merged | The pull request that proposed it merged |
| Rejected | A person closed the pull request that proposed it. It comes back only once its jobs double |
| Expired | A candidate had no new evidence for 90 days |

## How it works

### Reading corrections

Before the pass's run is queued, the control plane settles the lessons that the last pass proposed.
A lesson is merged when its pull request merged, and rejected when a person closed it. It is a
candidate again when the pass ended without a pull request.

Then the control plane reads each job merged in the last 90 days that no pass read yet. It reads at
most 50 jobs a pass, oldest first. It keeps each job's **corrections**:

- a review comment, a comment on the pull request, or a reply in the job's log. The message and the
  comments of a person who sent the job back from a gate count as one reply. A commit or a run must
  follow each of them before the merge.
- each commit that a person pushed onto the job's branch

Only team members who may start jobs make corrections, matched by their GitHub login. Bots and
Jidoka's own account never do. Failed runs and PR Steward's fix runs are more supporting evidence,
but they never make a lesson qualify alone. Each quote has its secrets masked and is cut at 2000
bytes.

The control plane marks a job as read, with its corrections, in one transaction. After a crash it
reads the job again, and the second read adds nothing.

The run gets every correction that no lesson holds yet in `prompts/lessons-input.json`. The file
also holds the candidate and rejected lessons, with their corrections. No step can change it.

### Qualifying lessons

A lesson qualifies when all of these are true:

- Its evidence comes from 3 jobs or more (the pipeline's `threshold` input).
- At least one piece of its evidence is a person's correction.
- The factory does not state it yet.

People can keep correcting a lesson that the factory states already. The pass then proposes sharper
words for it. No lesson qualifies until the passes read 10 merged jobs from the last 90 days
(`min_merged_jobs`). A pass proposes at most 5 lessons, those with the most jobs first. The pass
also proposes removing rules that no correction touched.

### Where a lesson goes

A lesson whose evidence all comes from one project belongs to that project. Its change goes in the
project's overlay, `factory/projects/<repo>/`. A lesson with evidence from two or more projects is
shared, and its change goes in `factory/`. Both land in the same pull request.

### The pull request

The pull request's body cites every piece of evidence. It says what the evidence is and who wrote
it, and links to it and to its job's pull request. It quotes the evidence in a fenced block longer
than any run of backticks in it. No comment can break out of its quote and read as the body. The
only text that an agent wrote there is each lesson's one-line statement, with Markdown escaped.

When the run ends, the control plane plans the pass again from what it keeps and the groups that the
run reported. The run decides only how the evidence groups. It never decides which evidence there is
or what qualifies.

## Limits

- The pass learns only from merged jobs, and only from people who may start jobs.
- It reads at most 50 jobs a pass, so a large backlog takes several passes.
- It changes only files under `factory/`. `jidoka lessons pr` refuses any other change.

## Try the pipeline that reads review comments

The recipe [`review-lessons.yaml`](../examples/pipelines/review-lessons.yaml) is an alternative
that we try out. It is an ordinary pipeline, with no code of its own in Jidoka. It reads review
comments on merged pull requests from GitHub, and proposes the lessons in the same kind of pull
request. The built-in lessons pass stays until this pipeline proves useful.

1. Copy the pipeline, its agent and its script into the factory:

   ```sh
   cp examples/pipelines/review-lessons.yaml factory/pipelines/
   cp examples/pipelines/agents/review-lessons.md factory/agents/
   cp examples/pipelines/scripts/review-lessons.py factory/scripts/
   ```

2. Make sure that the runner has `python3` and `gh`.
3. Give the job a [token that reads the pull requests](#the-token-that-reads-the-pull-requests).
4. Copy [`examples/automations/review-lessons.md`](../examples/automations/review-lessons.md) to
   `factory/automations/`. Set `repo` to the repository that holds `factory/`, and `repositories`
   to the ones to learn from.
5. Run `jidoka reload`, then run the automation from the Automations page.

The output of the `collect` step says how many comments count and why it left out the others. If no
lesson comes up, the job ends with no pull request.

| Input | What it sets | Default |
| --- | --- | --- |
| `repositories` | The GitHub repositories to read, with a space between them | The job's own |
| `days` | How many days back the job reads merged pull requests | `31` |
| `threshold` | How many pull requests the comments of a lesson must come from, `2` or more | `2` |
| `branch_prefix` | Which pull requests count, by the start of their branch. Empty reads them all | `jidoka/` |

### The token that reads the pull requests

The job reads with the [token that only reads](credentials.md#which-token-an-agent-gets). What that
token reaches depends on your setup:

| Setup | What the job can read |
| --- | --- |
| A [GitHub App](github-app.md) | Its own repository. That is enough when one repository holds both the code and `factory/` |
| No app | Each repository that the runner's `JIDOKA_READ_TOKEN` reads. Without that token, each one that `GH_TOKEN` reads |

With an app, reading any other repository needs a token of your own:

1. On GitHub, make a fine-grained token for only those repositories. Give it read access to pull
   requests and issues, and nothing else.
2. In `runner.yaml`, add it as a [credential](credentials.md#keep-keys-out-of-steps):

   ```yaml
   credentials:
     - name: REVIEW_COMMENTS_TOKEN
       hosts: [api.github.com]
   ```

3. Restart the runner.

**Caution:** Every step of every job on that runner can read those repositories with this token. A
label on the runner does not keep other jobs away. Leave out each repository that other jobs must not
read, or start this runner only for this pipeline.

### How the two compare

| | The lessons pass | The `review-lessons` pipeline |
| --- | --- | --- |
| What it learns from | Comments, replies on the job page, notes at a gate, commits by people and failed runs | Review comments and other comments on the pull request |
| Whose comments count | People who may start jobs | People who can write to the repository |
| What it remembers | Every correction and lesson, also the ones that you rejected | Nothing. It works from a date |
| Evidence for a lesson | 3 jobs or more | 2 pull requests or more |
| What it can change | Anything under `factory/` | `prompts/rules.md` and `skills/`, shared or for one project |
| Its pull request | Quotes each piece of evidence | Links each comment and quotes none |
| Forges | GitHub and Forgejo | GitHub |

- **The same lesson can come twice.** The pipeline does not know what it proposed before. It can
  propose a lesson again after you closed its pull request, or while that one is still open.
- **A lesson can be missed.** Two comments that are further apart than `days` never meet.
- **Comments from the account that opened the pull request do not count.** If Jidoka opens pull
  requests with your own account, your comments there do not count either.

A comment counts only when a commit followed it before the merge. Bots never count, and the pipeline
has no merge step. The `propose` step reads the comments from GitHub again, and refuses a lesson that
cites a comment which is not there. The agent can still group comments that do not belong together,
so open the links before you merge.

**Caution:** The pull request names the repositories and links the comments, and an agent wrote its
rules after it read them. If `factory/` is in a public repository, do not read private ones.
