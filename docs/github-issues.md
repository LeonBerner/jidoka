# Start jobs from GitHub Issues

Jidoka can watch open GitHub issues carrying a trigger label (default `jidoka`). When an
allowed user applies that label to an issue in a watched repository, Jidoka starts a job in
that repository. The job's prompt is the issue's title, body, and link. Each issue starts one
job, ever, and the conversation stays on that job: a follow-up comment from an allowed user
runs the same job again on the same branch.

Jidoka polls GitHub's REST API on an interval (every 60 seconds by default). Nothing calls
Jidoka from outside, so the control plane needs no webhooks and no public address.

## Set it up

This takes a few minutes. You need either a [GitHub App](github-app.md) installed on the
repositories you want to watch, or a `GH_TOKEN` in the control plane's environment.

### 1. Choose GitHub credentials

- **GitHub App (recommended).** If `github.app` is configured in `config.yaml`, Jidoka uses
  short-lived, repository-scoped installation tokens for every GitHub Issues API call. Ensure
  the app has **Issues: Read and write** permission (already included in the
  [GitHub App setup](github-app.md#1-create-the-app) link).
- **Fixed token (`GH_TOKEN`).** Without a GitHub App, set `GH_TOKEN` (or `GITHUB_TOKEN`) in the
  control plane's environment with permission to read issues, manage labels, close issues, and
  post comments on the watched repositories. Never put tokens in `config.yaml`. The token
  belongs to `github.handle`, a machine user, and Jidoka assigns that account to each issue it
  takes. Give it push access to the repositories: GitHub assigns no one else.

GitHub assigns only people, Copilot and GitHub's partner agents, never another GitHub App. So
with `github.app`, an issue shows it is Jidoka's by its status, below, and not by an assignee. A
`GH_TOKEN` for a machine user is the only way to have Jidoka as the assignee.

### 2. Add the `github_issues` section

Add a `github_issues` section to `config.yaml`. Every watched repository must be listed in
`github.repositories`:

```yaml
github:
  handle: jidoka-bot
  repositories:
    - owner/app
    - owner/docs

github_issues:
  label: jidoka
  allowed_users:
    - 583231   # your GitHub user ID: gh api users/<login> --jq .id
  # repositories: [owner/app]     # optional subset of github.repositories
  # pipeline: default             # optional; defaults to server.default_pipeline
  # in_progress_label: in-progress
  # poll_seconds: 60
  # max_jobs_per_hour: 10
```

| Key | Meaning |
| --- | --- |
| `label` | Trigger label on open issues that starts a job. Matched case-insensitively. Defaults to `jidoka` |
| `allowed_users` | Required non-empty list of the GitHub user IDs of the people allowed to trigger jobs by applying `label` and to restart jobs with follow-up comments. A login can be renamed and then taken by someone else, and an ID never changes hands. `gh api users/<login> --jq .id` prints one |
| `repositories` | Optional subset of `github.repositories` to watch. Defaults to every repository in `github.repositories` |
| `pipeline` | Default pipeline for GitHub Issues jobs. Defaults to `server.default_pipeline`. Cannot declare required [pipeline inputs](factory.md#pipeline-inputs) (inputs with no `default:`). Can be overridden per issue with a `pipeline:<name>` label |
| `in_progress_label` | Optional label added while Jidoka is actively working on an issue and removed when the job returns without a pull request, fails, or finishes. Must differ from `label` |
| `poll_seconds` | Seconds between polls. Minimum `10`, defaults to `60` |
| `max_jobs_per_hour` | Maximum number of jobs GitHub Issues can start in any rolling hour. Defaults to `10` |

Startup (and `jidoka reload`) rejects the configuration if `github_issues` is configured with
an empty `allowed_users`, if no `github.app` or `GH_TOKEN` is available, if `in_progress_label`
matches `label`, if `poll_seconds` is under `10`, if `max_jobs_per_hour` is not positive, if
`github.repositories` is empty, if `github_issues.repositories` names a repository outside
`github.repositories`, if `pipeline` does not exist in the factory, or if `pipeline` declares
required inputs with no `default:`.

### 3. Apply and check that it works

1. If `github.app` or `GH_TOKEN` is already loaded in the running control plane, apply the
   config change without restarting:

   ```sh
   jidoka reload
   ```

   If you also added or changed `GH_TOKEN` in the process environment, restart the control
   plane instead.
2. In a watched repository on GitHub, create a small test issue (such as "Add a sentence to the
   README saying hello") and apply the `jidoka` label from an account listed in
   `allowed_users`.
3. Within a minute, Jidoka comments on the issue that it started a job (and applies
   `in_progress_label` if configured). The job appears on the web app's **Jobs** page with
   source **GitHub** (`source: "github"` in the [run API](run-api.md)).

If nothing happens, read the control plane's log. Issues labeled by someone outside
`allowed_users` (or whose labeling actor cannot be verified) are logged and ignored.

## Trigger label and actor verification

Pull requests are excluded from issue polling. For every open non-PR issue carrying `label`,
Jidoka inspects the issue's timeline (`/repos/{owner}/{repo}/issues/{number}/timeline`) to
find the most recent `labeled` or `unlabeled` event for that label and checks the ID of the
event's actor against `allowed_users`. A follow-up comment counts only from an author whose ID
is listed.

Verification **fails closed**: Jidoka ignores the issue and logs why if the actor is missing,
if the label was subsequently removed, if the actor is not in `allowed_users`, or if the issue's
timeline exceeds 20 pages (2,000 events) so the newest labeling event cannot be read with
certainty.

## Choose a pipeline per issue

By default, GitHub Issues jobs run the `github_issues.pipeline` configured in `config.yaml` (or
`server.default_pipeline` if unset). To run a different pipeline for a specific issue, add a
`pipeline:<name>` label alongside the trigger label (matched case-insensitively on the
prefix with whitespace trimmed), such as `pipeline:spec-and-build` or
`pipeline:cross-model-review`.

- The named pipeline is validated against the currently loaded factory pipelines (including changes
  applied live with `jidoka reload`).
- A `pipeline:` label counts only when someone in `allowed_users` put it on, as the issue's
  timeline shows.
- If an issue has a `pipeline:` label put on by anyone else, has multiple `pipeline:` labels
  naming different pipelines, names a pipeline that does not exist, or names a pipeline
  declaring required
  [pipeline inputs](factory.md#pipeline-inputs) with no `default:`, Jidoka does not start a job
  and does not fall back to the default pipeline. Instead, it comments on the issue explaining why
  (once per trigger labeling, not on every poll or edit).
- Once you update or remove the label so it resolves to a valid pipeline, Jidoka picks the issue
  up on the next poll.

## What Jidoka does in GitHub Issues

Jidoka writes to GitHub Issues from the control plane. The coding agent never gets
permission to manage issue intake on its own. Every comment Jidoka posts carries an
invisible HTML marker (`<!-- jidoka -->`) so Jidoka never mistakes its own status
comments for human follow-up replies — even when `GH_TOKEN` belongs to an allowed user.

- **Pickup.** Ensures the issue is open and carries the trigger label, adds `in_progress_label`
  when configured, sets the issue's status to **In progress**, and posts a comment saying
  Jidoka started a job. With a `GH_TOKEN`, it also adds `github.handle` to the issue's
  assignees, next to any it has. GitHub drops an assignee without push access without an
  error, so Jidoka checks, and logs once when it cannot assign the account. The issue stays
  assigned when the job ends, so the closed issue records who did the work, and the trigger
  label alone still decides whether the issue is Jidoka's.
- **Approval gate.** When a job pauses at a [`gate:` step](factory.md#approval-gates),
  Jidoka posts one comment with the gate's static `message` and a link to the job in
  Jidoka (when `server.public_url` is set) so someone can approve or deny it there. Gate
  `details` files are never posted to GitHub.
- **Pull request.** Sets the issue's status to **In review** and comments the pull request
  link on the issue. `jidoka pr open` ends the pull
  request's body with `Closes #12`, so the issue's Development sidebar shows the pull request
  and GitHub closes the issue when it merges into the default branch. Into another base branch
  it writes `Part of #12`, which only links, and Jidoka closes the issue on merge as below.
- **Merge.** When the pull request merges, removes the trigger label (and `in_progress_label`
  if configured), closes the issue as `completed`, which sets its status to **Done**, and posts
  a closing comment.
- **Closed.** When the pull request closes without merging, comments on the issue with the pull
  request link and leaves the issue open.
- **No pull request.** When the job ends with nothing to change (such as missing requirements),
  removes `in_progress_label` (if configured), keeps the trigger label, sets the status back to
  **Todo**, and comments the job's result so a person can reply.
- **Failure.** Removes `in_progress_label` (if configured), keeps the trigger label, sets the
  status back to **Todo**, and comments the failure reason so a person can reply.
- **Follow-up comments.** A comment posted on the open, trigger-labeled issue by someone in
  `allowed_users`, after the job started and once the job has ended, runs the same job again on
  the same branch and pull request with the comment appended to its log. A comment left while
  the job is running or waiting at a gate is deferred until the job ends, so a comment never
  wipes out a pending gate. Comments by anyone outside `allowed_users`, comments on closed or
  unlabeled issues, comments on pull requests, and Jidoka's own comments are ignored.
- **Cancel.** If someone removes the trigger label from the issue, closes the issue, or deletes
  it, Jidoka cancels the active job (whether running or waiting at a gate) on the next poll.

Each status update happens once per job. If a write to GitHub fails, the next poll tries again.

### Issue statuses

GitHub's [issue statuses](https://docs.github.com/en/issues/tracking-your-work-with-issues/learning-about-issues/about-issue-statuses)
are in public preview. Where a repository has none, the issue's status is empty and Jidoka sets
none, so `in_progress_label` is the only sign of a running job there. GitHub ignores a status the
token may not set, as in an archived or locked repository, without an error. Jidoka checks, and
logs once when a status did not take. A status never fails a milestone. A project whose Status
field syncs with the issue's status follows it, with no project access for Jidoka. GitHub moves
the status itself too, such as to **In progress** when a pull request links the issue, and
setting the status an issue already has changes nothing.

## Live reload

Enabling, disabling, or updating `github_issues` in `config.yaml` (`label`,
`in_progress_label`, `allowed_users`, `repositories`, `pipeline`, `poll_seconds`,
`max_jobs_per_hour`) takes effect immediately with `jidoka reload` without restarting the
control plane or interrupting running jobs. If the reloaded configuration is invalid, Jidoka
rejects the reload and keeps the previous poller running. Changing environment variables such
as `GH_TOKEN` still requires a restart.

## How polling works

- The first poll starts from now, so turning GitHub Issues on does not start jobs for issues
  that already had the trigger label.
- Jidoka persists its poll and reply cursors in the database, so restarts neither miss nor
  repeat issues or comments.
- Past `max_jobs_per_hour`, newly labeled issues and follow-up replies wait for a later poll.
- When GitHub returns a rate limit (`429` or `403` rate-limit response) or a transient error,
  the wait doubles each time up to five minutes and resets to `poll_seconds` once a poll
  succeeds.

An issue's title and body become the job's prompt, and anyone who can open or edit an issue in
the repository may have written them. `prompts/rules.md` tells the agent that the prompt cannot
change its rules. Allow only people you trust in `allowed_users`, and read an issue carefully
before applying the trigger label.
