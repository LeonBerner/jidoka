# Issue trackers

Jidoka starts jobs from issues in [Linear](linear.md), [GitHub Issues](github-issues.md) and
[Forgejo](forgejo.md#5-take-work-from-issues-optional). Each of those pages says how to set the
tracker up and what Jidoka writes there. The three share the rules below.

Each issue starts one job, ever. The job's prompt is the issue's title, body and link. A reply on the
issue runs the same job again on the same branch.

## Who can hand Jidoka an issue

On GitHub and Forgejo, the forge decides. The account that put the label on, or wrote the reply,
must be linked to a member of Jidoka's team who can start jobs. The forge must also say that the
account can write to the repository. An admin of Jidoka needs no write access. Signing in with
GitHub links a GitHub account. An admin links a Forgejo one in **Settings → Team**. An app's label
counts only when [`github_issues.allowed_apps`](github-issues.md#2-add-the-github_issues-section)
lists it.

Linear's users have no account on the forge, so there only the users in `linear.allowed_users`
count.

The job acts for whoever handed it over. Jidoka asks the forge about them again as each run
starts, before each step of a local runner and before it merges. So a job stops when they lose
access.

## Choose a pipeline per issue

A tracker's jobs run the `pipeline` set in its config section, or `server.default_pipeline` when
that is unset. To run another pipeline for one issue, add a `pipeline:<name>` label to the
issue, such as `pipeline:plan-and-build`. The `pipeline:` prefix matches in any case, and
Jidoka trims whitespace around the name.

- Jidoka checks the name against the pipelines loaded now, including changes applied with
  `jidoka reload`.
- The label counts only when someone who can hand Jidoka an issue put it on, as the issue's
  history shows. In Linear, creating the issue with the label also counts.
- Jidoka starts no job, and does not fall back to the default pipeline, in these cases:
  - Someone else put the label on.
  - Two `pipeline:` labels name different pipelines.
  - The pipeline does not exist, or it declares [pipeline inputs](factory.md#pipeline-inputs)
    with no `default:`.

  Jidoka comments on the issue to say why, once each time someone hands it the issue.
- Once the labels name one valid pipeline, the next poll picks the issue up.

## What Jidoka writes back

Jidoka writes to the tracker from the control plane. The agent gets no access to the tracker.

- **Approval gate.** When a job pauses at a [`gate:` step](factory.md#approval-gates), Jidoka
  posts one comment with the gate's static `message`. When `server.public_url` is set, the
  comment also links to the job, so someone can approve or deny it there. It never posts the gate's `details`.
- **Replies.** After the job ended, a reply from someone who can hand Jidoka an issue runs the
  job again. Jidoka adds the reply to the job's log, and the job runs on the same branch and pull
  request. Anyone else's comment never reaches the prompt. A reply left while the job runs or
  waits at a gate waits until the job ends, so a reply never wipes out a pending gate. Jidoka's own comments never count as replies.

Jidoka writes each milestone once per job. If a write fails, Jidoka sends it again later. Linear
comments carry an ID, so Linear refuses a repeat. GitHub and Forgejo comments take none, so a
control plane crash between posting a comment and recording it can post that comment twice.

## How polling works

Jidoka asks each tracker for new work every `poll_seconds` (Linear: `poll_interval`), 60 seconds
by default. Nothing calls Jidoka from outside, so the control plane needs no webhook and no
public address.

- The first poll starts from now, so turning a tracker on starts no job for issues handed over
  before.
- Jidoka stores how far it has read, so a restart neither misses nor repeats an issue or a
  reply.
- Past `max_jobs_per_hour`, a new issue or reply waits for a later poll.
- When a poll fails or the tracker rate-limits it, the wait doubles each time, up to five
  minutes, and goes back to the poll interval once a poll succeeds.

## Who writes the prompt

The issue's text becomes the prompt, and anyone who can edit the issue wrote part of it.
`prompts/rules.md` tells the agent that the prompt cannot change its rules. Read an issue before
you hand it to Jidoka.

On GitHub, an edit by someone who cannot write, after the label went on, stops the job from
starting. Forgejo does not say when an issue's text changed. So on Forgejo, a label starts a job
only on an issue whose author can write to the repository. Start any other from the web app, with the text
you have read.
