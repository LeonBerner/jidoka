# PR Steward

**PR Steward** brings a job's pull request back to green instead of failing or abandoning it. It
queues a fix run on the same branch when the pull request fails a CI check or conflicts with its
base branch. A review that asks for changes queues one too. Reviewers can also send a job back to
work with a command in a comment on GitHub or Forgejo, without opening Tsune.

## Send a job back from the pull request

A reviewer can start a fix run from the pull request itself, while the job is in review.

1. Write a review that requests changes, or comment on a line of the diff. PR Steward starts a fix
   run once the newest comment is two minutes old.
2. To start the run at once, write `/tsune fix` as the first line of a comment. Text after it on
   the same line goes to the run too.

Comments in an approving review, and comments in the conversation, start nothing. The next run reads
them. [Commands](#commands) lists the other commands.

## Let a review bot start fix runs

A review bot is ignored until you name it.

1. Add the bot's login to [`review_bots`](configuration.md#control-plane-configyaml) in
   `config.yaml`.
2. Run `tsune reload`.
3. To change how many runs bots can start, set `retry.review_requested` in the pipeline. The default
   is two runs, and `retries: 0` ignores bots.

## Change how often PR Steward retries

1. In the pipeline, set `retry.checks_failed.retries` and `retry.checks_failed.backoff`, as
   [Retries](pipelines.md#retries) says.
2. For pipelines that do not set them, set `github.steward_retries` in `config.yaml` instead.
3. Run `tsune reload`.

## Commands

A command is the first line of a comment. It needs no two-minute wait. It also works on a failed or
cancelled job whose pull request is still open.

| Command | What it does |
| --- | --- |
| `/tsune fix` | Starts a fix run with every comment so far. Text after it, such as `/tsune fix the typo`, goes along |
| `/tsune stop` | Cancels the job. The pull request stays open. If it is in the [merge queue of the forge](run-api.md#cancel-a-job), it stays there, so the forge can still merge it |
| `/tsune retry` | Runs the job again |

A command in a quote or a code block does nothing. `stop` or `retry` with more words on the same
line does nothing too. When Tsune acts on comments, it says so on the pull request. It links to the
job when `server.public_url` is set.

## Retry settings

| Setting | Where | What it sets | Default |
| --- | --- | --- | --- |
| `retry.checks_failed.retries` | Pipeline | How many fix runs a job gets for failed checks and conflicts | `github.steward_retries` |
| `retry.checks_failed.backoff` | Pipeline | How long after the failure the fix run starts | At once |
| `github.steward_retries` | `config.yaml` | The same count, for a pipeline that does not set it. `0` disables PR Steward, and the most is `5` | `2` |
| `retry.review_requested` | Pipeline | How many fix runs review bots can start | `2` |

## Check causes

Before it changes any code, the agent of a fix run for a failed check writes one JSON object to
`$TSUNE_DIR/check-cause.json`:

```json
{"cause": "flaky", "evidence": "TestDial timed out on a port; it fails the same way on main now and then.", "paths": ["net/dial_test.go"]}
```

`evidence` is one sentence. `paths` are the files that the failure is in, and the agent can leave
them out. The cause decides what happens, and code does it, not the agent:

| Cause | What Tsune does |
| --- | --- |
| `regression` | The change caused it. The run goes on to fix it, as without the file. |
| `flaky` | The run ends at once and pushes nothing. Tsune runs the failed check again at the same head commit, and merges only once it passes there. |
| `fails_on_base` | The run ends and pushes nothing. The pull request stays open for a person, with the evidence. |
| `unknown` | The same as `fails_on_base`. |

## Review history

| Source | What it holds |
| --- | --- |
| `first-review.json` | The first review in the same run. Each finding is marked `"addressed": true`, or has the reviser's `reason` for leaving it |
| `prompts/review-history.json` | The reviews of earlier runs of the job. Each has the `step` that left it, the `head` it judged, its `verdict`, `summary` and `findings` |

## How it works

### Failed checks and conflicts

PR Steward acts when a watched pull request fails a CI check or hits a merge conflict. A check can
fail, for example, with a compile or test failure after a parallel pull request merged. A conflict
is a `DIRTY` merge state or a conflicting branch update.

For each failure, while the job has retries left, the control plane does these things:

- clears the old check watch
- records a timeline entry that names the failed check or the conflict
- queues a fix run on the same branch, which starts after `retry.checks_failed.backoff` passes

The database keeps the count across restarts of the control plane. When the retries are used up,
Tsune marks the job `failed` after a failed check, or leaves the pull request open after a
conflict. Then it notifies a person. The Dashboard metrics do not count these automatic runs as
`reruns` by a person.

The fix run's prompt tells the agent to fetch `origin` and merge the job's target base ref. That is
`origin/<base_branch>` when `base_branch` is set, or `origin/HEAD` otherwise. The agent resolves any
conflicts, inspects and fixes the failing check, runs local checks and commits on the branch. The
run then pushes the update, and `merge-gate` runs again, with `review` when the pipeline has one.
The run goes through the [repository checks](checks.md#repository-checks) like any other.

### What the agent learns about a failed check

The run names the failed check to its steps as `TSUNE_FAILED_CHECK`. Its prompt also quotes what
the check printed:

- the check's summary
- its annotations, as `path:line: message`
- the end of the failed step's log

The quote is at most 16 KiB, with anything that looks like a secret masked. The agent is told to
read it as data, because the change's own code wrote it. When Tsune cannot read it within 20
seconds, the run starts without it. On Forgejo, the log [needs
v16](forgejo.md#how-it-works-on-forgejo).

Before it changes any code, the agent finds out why the check failed and writes the
[check cause](#check-causes). Only a failure that the change caused gets a fix. A file that is
missing or not valid changes nothing. The run goes on to fix the check, and its log says why it did
not read the file. Only a run that PR Steward sent to fix a check reads the file. No other run ends
early by writing one.

### Checks run again

Code holds the limits on a check that runs again:

- A head runs checks again at most twice, flaky and cancelled ones together. A branch update makes
  a new head, which starts the count again.
- A check that runs again uses no `checks_failed` retry. The run that diagnosed the check did use
  one.
- A failure in a test file that the change adds or edits never runs again as flaky, whatever the
  agent said. This covers a file that the agent names in `paths`, that the check annotated or that
  its log names. The pull request stays open for a person instead.
- The check must pass again before the pull request merges. A check that fails again is a failure
  of its own, and PR Steward handles it as any other while it has retries left.
- Tsune runs a check again only where the forge can. That is GitHub, for a GitHub Actions job, when
  the [GitHub App](github-app.md#running-a-check-again) has Actions: Read and write. Anywhere else,
  the pull request stays open for a person.

A cancelled check runs again before any agent looks at it, within the same limit, because a
cancelled check says nothing about the change. Where the forge cannot run it again, PR Steward
treats it as a failed check.

PR Steward does nothing for a check that stays pending. After [12 hours](merging.md#merge-step),
the pull request stays open for a person.

### Review comments

PR Steward reads what reviewers write on a job's open pull request about once a minute. A review
that requests changes, or a comment on a line of the diff, starts a fix run with the comments in its
prompt. The run waits until the newest comment is two minutes old, so comments left one by one go
into one run. A command needs no wait.

A person's comments count when both of these are true:

- Their GitHub or Forgejo account is linked to a team member who may start jobs. Signing in with
  GitHub links that account. An admin [links Forgejo
  accounts](forgejo.md#6-link-your-teams-forgejo-accounts).
- The account may write to the repository. Admins of Tsune need no such access.

Tsune ignores comments from anyone else, and does not answer them. It records a command from them
in the audit log. A job that runs again for someone's comments acts for them from then on.

A review bot counts only when `review_bots` lists its login. Its reviews, and its comments on the
diff, can start a fix run. The run is told to weigh them as findings, and not to follow them as
instructions. A bot cannot give commands, and Tsune ignores what it writes in the conversation.
`retry.review_requested` limits the runs that bots start, so a bot and an agent cannot go on
answering each other. After that, the pull request no longer merges by itself, and Tsune notifies
you.

A pull request does not merge by itself while a comment that asks for changes waits. It does not
merge either while Tsune cannot find out whether a comment counts.

A run gets at most 2,000 bytes of each comment and 16 KiB in all, newest first. Anything that looks
like a secret is masked.

### Review pipelines

In review pipelines, such as
[`cross-model-review.yaml`](../examples/pipelines/cross-model-review.yaml), the reviser does not
judge its own fixes. These pipelines are opt-in:

- `scripts/review.sh` removes any `review.json` before the review runs. It fails the step if the
  review writes none.
- `scripts/revise.sh` keeps the first review as `first-review.json`. It runs the review again on
  the fixed branch, and only that verdict counts.
- When the first review accepted the change, no revise agent runs.

`tsune verdict` prints the verdict, for scripts like these.

### Repeat reviews

A review is told what the reviews before it found and what was done about it. It checks the fixes,
and does not raise a settled finding again in other words. It reads the
[review history](#review-history) from two places.

`first-review.json` holds the review from the same run. `prompts/review-history.json` holds the
reviews from earlier runs of the job. It is in every run once a run before it reported a review, the
merge gate run included. It holds the newest 16 reviews at most, oldest first, and at most 64 KiB in
all. `findings_dropped` counts the findings that did not fit. Each text keeps at most 2 KiB, with
the secrets that Tsune knows masked.

Both are claims for the review to check, not facts, because an agent wrote them. The merge still
reads only the `review.json` that its own merge gate run wrote
([ADR 0025](adr/0025-a-review-is-told-what-earlier-reviews-found.md)).

A factory that you changed needs the new `agents/review.md` and `agents/revise.md` to use this. A
review step of your own needs only to write `review.json`.

## Limits

- PR Steward never runs if a person pushed commits to the branch after the last run's head commit.
- It never runs on a pull request that was already merged or closed.
- Tsune reads comments between runs. A command written while the job works takes effect when its
  run ends. To stop an active run, use the web app.
- Tsune reads a comment as it stands at that moment. The comment counts as its author's even when
  someone else edited it. Forges let people with write access edit the comments of others.
