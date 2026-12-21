# Issue trackers

Jidoka starts jobs from issues in [Linear](linear.md), [GitHub Issues](github-issues.md) and
[Forgejo](forgejo.md#5-take-work-from-issues-optional). Each issue starts one job, ever. The job's
prompt is the issue's title, body and link. A reply on the issue runs the same job again, on the same
branch. Each tracker's page says how to set it up and what Jidoka writes there. The rules here apply
to all three.

## Choose a pipeline per issue

A tracker's jobs run the `pipeline` set in its config section, or `server.default_pipeline` when that
is not set. To run another pipeline for one issue, do these steps:

1. Add a `pipeline:<name>` label to the issue, such as `pipeline:plan-and-build`. The `pipeline:`
   prefix matches in any case, and Jidoka trims whitespace around the name.
2. Hand the issue to Jidoka as usual. In Linear, a label that was on the issue when someone created
   it counts too.

If the label does not count, Jidoka comments on the issue to say why, once each time that the issue
is handed to it. Fix the labels. Once they name one valid pipeline, the next poll picks the issue up.

## Choose a base branch per issue

A job checks out the default branch of its repository, and its pull request goes into that branch.
To use another branch for one issue, do these steps:

1. Add a `base:<branch>` label to the issue, such as `base:release/1.2`. The `base:` prefix matches
   in any case, and Jidoka trims whitespace around the name. The branch name keeps its case.
2. Hand the issue to Jidoka as usual.

The label counts only when someone who may start jobs put it on. Jidoka starts no job in these
cases:

- The label does not name a valid branch name.
- Two labels name different branches.
- The repository has no branch with that name.

Jidoka then comments on the issue to say why, once each time that the issue is handed to it. Fix
the labels, and the next poll picks the issue up. If the forge does not answer, Jidoka tries again at
the next poll and comments nothing.

## Tracker settings

| | Linear | GitHub Issues | Forgejo issues |
| --- | --- | --- | --- |
| Section in `config.yaml` | `linear` | `github_issues` | `issues` in an entry of `forges` |
| A job starts when | An allowed user delegates or assigns the issue to the app | A team member puts `label` on | A team member puts `label` on |
| Who counts | The users in `allowed_users` | [Linked team members](#who-can-hand-jidoka-an-issue), and apps in `allowed_apps` | [Linked team members](#who-can-hand-jidoka-an-issue) |
| Poll setting | `poll_interval`, default `60s` | `poll_seconds`, default `60` | `poll_seconds`, default `60` |
| Default `max_jobs_per_hour` | 20 | `10` | `10` |
| Source in the web app | **Linear** | **GitHub** | **Forgejo** |

## How it works

### Who can hand Jidoka an issue

On GitHub and Forgejo, the forge decides. The account that put the label on, or wrote the reply,
must be linked to a member of Jidoka's team who may start jobs. The forge must also say that the
account may write to the repository. An admin of Jidoka needs no write access.

- Sign-in with GitHub links a GitHub account.
- An admin links a Forgejo account on **Settings → Team**.
- An app's label counts only when [`github_issues.allowed_apps`](github-issues.md#settings) lists
  the app.
- Linear's users have no account on the forge, so in Linear only the users in
  `linear.allowed_users` count.

The job acts for whoever handed it over. Jidoka asks the forge about them again as each run starts,
before each step of a local runner, and before it merges. A job stops when that person loses access.

### How Jidoka checks a pipeline label

- Jidoka checks the name against the pipelines loaded now, changes applied with `jidoka reload`
  included.
- The label counts only when someone who can hand Jidoka an issue put it on, as the issue's history
  shows.
- Jidoka starts no job, and does not fall back to the default pipeline, when the label does not
  count. It also starts no job when two `pipeline:` labels name different pipelines. The same holds
  when the pipeline does not exist, or declares [pipeline inputs](pipelines.md#pipeline-inputs) with
  no `default:`.

### What Jidoka writes back

Jidoka writes to the tracker from the control plane. The agent gets no access to the tracker.

- **Approval gate.** When a job pauses at a [`gate:` step](pipelines.md#pause-a-job-for-approval), Jidoka
  posts one comment with the gate's static `message`. When `server.public_url` is set, the comment
  links to the job, so that someone can approve or deny it there. Jidoka never posts the gate's
  `details`.
- **Replies.** A reply after the job ended, from someone who can hand Jidoka an issue, runs the job
  again. Jidoka adds the reply to the job's log, and the run uses the same branch and pull request.
  Anyone else's comment never reaches the prompt.
- **Replies to a running job.** A reply left while the job runs or waits at a gate waits until the
  job ends. A reply never wipes out a pending gate.
- **Jidoka's own comments** never count as replies.

Jidoka writes each milestone once for each job. If a write fails, Jidoka sends it again later. Linear
comments carry an ID, so Linear refuses a repeat.

### How polling works

Jidoka asks each tracker for new work every `poll_seconds`, or `poll_interval` in Linear, which is
60 seconds by default. Nothing calls Jidoka from outside, so the control plane needs no webhook and
no public address.

- The first poll starts from now, so a tracker that you turn on starts no job for issues handed over
  before.
- Jidoka stores how far it read, so a restart neither misses nor repeats an issue or a reply.
- Past `max_jobs_per_hour`, a new issue or reply waits for a later poll.
- When a poll fails, or the tracker limits its rate, the wait doubles each time, up to five minutes.
  It goes back to the poll interval once a poll succeeds.

## Limits

- **Anyone who can edit the issue wrote part of the prompt.** The issue's text becomes the prompt.
  `prompts/rules.md` tells the agent that the prompt cannot change its rules. Read an issue before
  you hand it to Jidoka.
- **Edits after the label.** On GitHub, an edit after the label went on, by someone who may not
  write, stops the job from starting. Forgejo does not say when an issue's text changed. There, a
  label starts a job only on an issue whose author may write to the repository. Start any other job
  from the web app, with the text that you read.
- **A comment can post twice.** GitHub and Forgejo comments take no ID. A control plane crash between
  posting a comment and recording it can post that comment twice.
