# Lessons from review comments

The recipe [`review-lessons.yaml`](../examples/pipelines/review-lessons.yaml) turns what people
ask for in review into changes to the factory. It reads the review comments on pull requests that
merged in the last month. An agent finds what people asked for on more than one pull request. The
pipeline then proposes those lessons in one pull request on the factory's own repository. A person
decides. The pipeline has no merge step, so its pull request never merges by itself.

It is an ordinary pipeline. Jidoka has no code of its own for it. It reads pull requests with `gh`,
so it works only on GitHub.

## Install the pipeline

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

## What the steps do

| Step | What it does |
| --- | --- |
| `checkout` | Checks out the repository that holds `factory/` |
| `collect` | Writes `corrections.json`: each comment by a person who can write to the repository, when a commit followed it before the merge |
| `learn` | `agents/review-lessons.md` groups the comments, edits the rules and skills, and lists its lessons in `lessons.json`. Its token only reads |
| `propose` | Reads the comments from GitHub again. It refuses a lesson from fewer pull requests than `threshold`, a comment that is not on GitHub, and a change to anything but `prompts/rules.md` and `skills/`. Then it opens the pull request |

## Review a lessons pull request

1. Read each lesson's one-line statement in the pull request's body.
2. Open each link under it. The body links each comment and quotes none.
3. Merge the pull request to teach the lessons to the agents, or close it to reject them.

## Limits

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
