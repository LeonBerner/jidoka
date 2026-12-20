# Start jobs from GitHub Issues

Jidoka can watch open GitHub issues that carry a trigger label (default `jidoka`). A team member
who may write to a watched repository can apply that label to an issue in it. Then Jidoka starts
a job there. [Issue trackers](trackers.md) describes what Linear, GitHub Issues and
Forgejo issues share: one job per issue, replies, a pipeline per issue, and polling.

## Set it up

This takes a few minutes. You need either a [GitHub App](github-app.md) installed on the
repositories that you want to watch, or a `GH_TOKEN` in the control plane's environment.

### 1. Choose GitHub credentials

- **GitHub App (recommended).** If `config.yaml` configures `github.app`, Jidoka uses
  short-lived installation tokens, scoped to one repository, for every GitHub Issues API call.
  Make sure that the app has **Issues: Read and write** permission. The
  [GitHub App setup](github-app.md#1-create-the-app) link already includes it.
- **Fixed token (`GH_TOKEN`).** Without a GitHub App, set `GH_TOKEN` (or `GITHUB_TOKEN`) in the
  control plane's environment. The token needs permission to read issues, manage labels, close
  issues and post comments on the watched repositories. Never put tokens in `config.yaml`. The
  token belongs to `github.handle`, a machine user, and Jidoka assigns that account to each issue
  that it takes. Give the account push access to the repositories: GitHub assigns no one else.

GitHub assigns only people, Copilot and GitHub's partner agents, never another GitHub App. So
with `github.app`, an issue shows it is Jidoka's by its status, below, and not by an assignee. A
`GH_TOKEN` for a machine user is the only way to have Jidoka as the assignee.

### 2. Add the `github_issues` section

Add a `github_issues` section to `config.yaml`. `github.repositories` must list every watched
repository:

```yaml
github:
  handle: jidoka-bot
  repositories:
    - owner/app
    - owner/docs

github_issues:
  label: jidoka
  # repositories: [owner/app]     # optional subset of github.repositories
  # pipeline: default             # optional; defaults to server.default_pipeline
  # in_progress_label: in-progress
  # poll_seconds: 60
  # max_jobs_per_hour: 10
  # allowed_apps: [41898282]      # apps whose labels start jobs, by account ID
```

Every key has a default, so `github_issues: {}` is enough to turn it on.

| Key | Meaning |
| --- | --- |
| `label` | Trigger label on open issues that starts a job. Jidoka matches it case-insensitively. Defaults to `jidoka` |
| `allowed_apps` | Optional account IDs of the apps whose label starts a job, such as a triage bot. No other app's label does, and there is no wildcard. Anyone who can make a listed app put the label on can start a job. So list only an app that acts for people you trust. `gh api 'users/<app>[bot]' --jq .id` prints one |
| `repositories` | Optional subset of `github.repositories` to watch. Defaults to every repository in `github.repositories` |
| `pipeline` | Default pipeline for GitHub Issues jobs. Defaults to `server.default_pipeline`. Cannot declare required [pipeline inputs](factory.md#pipeline-inputs) (inputs with no `default:`). A `pipeline:<name>` label overrides it for one issue |
| `in_progress_label` | Optional label that Jidoka adds while it works on an issue. Jidoka removes it when the job returns without a pull request, fails or finishes. Must differ from `label` |
| `poll_seconds` | Seconds between polls. Minimum `10`, defaults to `60` |
| `max_jobs_per_hour` | Maximum number of jobs GitHub Issues can start in any rolling hour. Defaults to `10` |

When `github_issues` is configured, startup (and `jidoka reload`) rejects the configuration in
any of these cases:

- An `allowed_apps` entry is not an account ID.
- No `github.app` or `GH_TOKEN` is available.
- `in_progress_label` matches `label`.
- `poll_seconds` is under `10`.
- `max_jobs_per_hour` is not positive.
- `github.repositories` is empty.
- `github_issues.repositories` names a repository outside `github.repositories`.
- `pipeline` does not exist in the factory.
- `pipeline` declares required inputs with no `default:`.

### 3. Apply and check that it works

1. If `github.app` or `GH_TOKEN` is already loaded in the running control plane, apply the
   config change without restarting:

   ```sh
   jidoka reload
   ```

   If you also added or changed `GH_TOKEN` in the process environment, restart the control
   plane instead.
2. In a watched repository on GitHub, create a small test issue, such as "Add a sentence to the
   README saying hello". Apply the `jidoka` label as a team member with write access to the
   repository.
3. Within a minute, Jidoka comments on the issue that it started a job. If `in_progress_label`
   is configured, Jidoka also applies it. The job appears on the web app's **Jobs** page with
   source **GitHub** (`source: "github"` in the [run API](run-api.md)).

If nothing happens, read the control plane's log, which says why Jidoka ignored an issue. The
audit log has each refusal as `forge.write.refused`.

## Trigger label and actor verification

Issue polling leaves out pull requests. For every open issue that is not a pull request and
carries `label`, Jidoka inspects the issue's timeline
(`/repos/{owner}/{repo}/issues/{number}/timeline`). It finds the most recent `labeled` or
`unlabeled` event for that label, and it checks the ID of the event's actor. That account must be
[linked to a team member who may write to the repository](trackers.md#who-can-hand-jidoka-an-issue),
or be an app in `allowed_apps`. A follow-up comment counts only from such an account too.

Verification **fails closed**. Jidoka ignores the issue and logs why in any of these cases:

- The actor is missing.
- Someone removed the label after that event.
- The actor may not write to the repository.
- The issue's timeline exceeds 20 pages (2,000 events), so Jidoka cannot read the newest labeling
  event with certainty.

When GitHub does not say what the actor may do, the issue waits for the next poll.

The label covers the title and body that were there when it went on. The title or body can change
after that. If one did and the issue's author may not write to the repository, Jidoka starts
nothing and comments to say so.
Read the issue again, then take the label off and put it back on.

## What Jidoka does in GitHub Issues

Every comment that Jidoka posts carries an invisible HTML marker, `<!-- jidoka -->`. So Jidoka
never takes its own comments for replies, even when `GH_TOKEN` belongs to a team member.

- **Pickup.** Jidoka makes sure that the issue is open and carries the trigger label. It adds
  `in_progress_label` when configured, and sets the issue's status to **In progress**. It posts
  a comment that says Jidoka started a job. With a `GH_TOKEN`, it also adds `github.handle` to
  the issue's assignees, next to any that the issue has. GitHub drops an assignee without push
  access without an error. So Jidoka checks, and logs once when it cannot assign the account.
  The issue stays assigned when the job ends, so the closed issue records who did the work. The
  trigger label alone still decides whether the issue is Jidoka's.
- **Pull request.** Jidoka sets the issue's status to **In review** and comments the pull
  request link on the issue. `jidoka pr open` ends the pull
  request's body with `Closes #12`. So the issue's Development sidebar shows the pull request,
  and GitHub closes the issue when the pull request merges into the default branch. For another
  base branch, it writes `Part of #12`, which only links. Then Jidoka closes the issue on merge,
  as below.
- **Merge.** When the pull request merges, Jidoka removes the trigger label (and
  `in_progress_label` if configured). It closes the issue as `completed`, which sets its status
  to **Done**, and posts a closing comment.
- **Closed.** When the pull request closes without merging, Jidoka comments on the issue with
  the pull request link and leaves the issue open.
- **No pull request.** The job can end with nothing to change, such as when requirements are
  missing. Then Jidoka removes `in_progress_label` (if configured) and keeps the trigger label.
  It sets the status back to **Todo**, and comments the job's result so that a person can reply.
- **Failure.** Jidoka removes `in_progress_label` (if configured) and keeps the trigger label.
  It sets the status back to **Todo**, and comments the failure reason so that a person can
  reply.
- **Follow-up comments.** Only a comment on the open, trigger-labeled issue counts as a
  [reply](trackers.md#what-jidoka-writes-back). Jidoka ignores comments on closed or unlabeled
  issues and on pull requests.
- **Cancel.** Someone can remove the trigger label from the issue, close the issue or delete it.
  Then Jidoka cancels the active job on the next poll, whether it is running or waiting at a
  gate.

### Issue statuses

GitHub's [issue statuses](https://docs.github.com/en/issues/tracking-your-work-with-issues/learning-about-issues/about-issue-statuses)
are in public preview. Where a repository has none, the issue's status is empty and Jidoka sets
none. So `in_progress_label` is the only sign of a running job there. GitHub ignores, without an
error, a status that the token may not set, as in an archived or locked repository. Jidoka
checks, and logs once when a status did not take. A status never fails a milestone. A project
whose Status field syncs with the issue's status follows it, with no project access for Jidoka.
GitHub also moves the status itself, such as to **In progress** when a pull request links the
issue. To set the status that an issue already has changes nothing.

## Live reload

`jidoka reload` applies a change to `github_issues` in `config.yaml` immediately. This covers
turning it on, turning it off, and changes to `label`, `in_progress_label`, `allowed_apps`,
`repositories`, `pipeline`, `poll_seconds` and `max_jobs_per_hour`. The reload does not restart
the control plane or interrupt running jobs. If the reloaded configuration is invalid, Jidoka
rejects the reload and keeps the previous poller running. A change to environment variables
such as `GH_TOKEN` still needs a restart.
