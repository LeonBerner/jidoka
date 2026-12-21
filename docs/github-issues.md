# Start jobs from GitHub Issues

Jidoka can start a job from a GitHub issue. Jidoka watches the open issues of your repositories for
a trigger label, `jidoka` by default. When a team member who may write to the repository puts the
label on an issue, Jidoka starts a job in that repository. [Issue trackers](trackers.md) has what
Linear, GitHub Issues and Forgejo issues share: one job for each issue, replies, a pipeline for each
issue, and polling.

## Set it up

Setup takes a few minutes. Jidoka needs GitHub credentials that reach the repositories that it
watches. Choose one of these:

| Credentials | What Jidoka does with them |
| --- | --- |
| A [GitHub App](github-app.md), set in `github.app` (recommended) | Jidoka makes a short-lived installation token for each GitHub Issues call, for that repository alone. The app needs **Issues: Read and write**, which the [setup link](github-app.md#1-create-the-app) already asks for |
| `GH_TOKEN`, or `GITHUB_TOKEN`, in the control plane's environment | The token must be able to read issues, manage labels, close issues and post comments on the watched repositories. It belongs to `github.handle`, a machine user. Give that account push access to the repositories, because GitHub assigns an issue to no one else |

Never put a token in `config.yaml`.

1. Make sure that every repository to watch is in `github.repositories`.
2. Add a `github_issues` section to `config.yaml`:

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
3. If you added or changed `GH_TOKEN` in the environment, restart the control plane. Otherwise
   apply the change with no restart:

   ```sh
   jidoka reload
   ```

4. In a watched repository, create a small test issue, such as "Add a sentence to the README saying
   hello".
5. Put the `jidoka` label on the issue, as a team member with write access to the repository.
   Within a minute, Jidoka comments on the issue that it started a job. If you set
   `in_progress_label`, Jidoka puts it on the issue.
6. Open the web app's **Jobs** page. The job shows with the source **GitHub**, which is
   `source: "github"` in the [run API](run-api.md).

If nothing happens, read the control plane's log, which says why Jidoka ignored the issue. The audit
log has each refusal as `forge.write.refused`.

## Settings

| Key | Meaning |
| --- | --- |
| `label` | The trigger label on an open issue that starts a job. It matches in any case. Defaults to `jidoka` |
| `allowed_apps` | The account IDs of the apps whose label starts a job, such as a triage bot. No other app's label does, and there is no wildcard. `gh api 'users/<app>[bot]' --jq .id` prints one |
| `repositories` | The repositories to watch, a subset of `github.repositories`. Defaults to every repository in `github.repositories` |
| `pipeline` | The default pipeline for jobs from GitHub Issues. Defaults to `server.default_pipeline`. It cannot declare required [pipeline inputs](pipelines.md#pipeline-inputs), which are inputs with no `default:`. A `pipeline:<name>` label [overrides it](trackers.md#choose-a-pipeline-per-issue) for one issue |
| `in_progress_label` | A label that Jidoka puts on while it works on an issue. It takes the label off when the job returns without a pull request, fails or finishes. It must differ from `label`. Optional |
| `poll_seconds` | The seconds between polls. Minimum `10`, defaults to `60` |
| `max_jobs_per_hour` | The most jobs that GitHub Issues can start in any rolling hour. Defaults to `10` |

A `base:<branch>` label on an issue
[chooses the base branch](trackers.md#choose-a-base-branch-per-issue) of its job.

Anyone who can make a listed app put the label on can start a job. List only an app that acts for
people you trust.

Startup and `jidoka reload` refuse the configuration in each of these cases:

- `allowed_apps` has an entry that is not an account ID.
- Jidoka has no `github.app` and no `GH_TOKEN`.
- `in_progress_label` is the same as `label`.
- `poll_seconds` is under `10`, or `max_jobs_per_hour` is negative.
- `github.repositories` is empty, or `github_issues.repositories` names a repository outside it.
- `pipeline` does not exist in the factory, or declares required inputs with no `default:`.

`jidoka reload` applies every change to `github_issues` with no restart, and running jobs go on.
This covers turning it on or off and each key in the table. If the new configuration is not valid,
Jidoka refuses the reload and keeps the previous poller. A change to an environment variable, such as
`GH_TOKEN`, needs a restart.

## How it works

### Who put the label on

Jidoka leaves pull requests out when it polls issues. For each other open issue with `label`, it
reads the issue's timeline, `/repos/{owner}/{repo}/issues/{number}/timeline`. It finds the newest
`labeled` or `unlabeled` event for the label, and checks the ID of the event's actor. That account
must be [linked to a team member who may write to the repository](trackers.md#who-can-hand-jidoka-an-issue),
or be an app in `allowed_apps`. A follow-up comment counts only from such an account too.

The check **fails closed**: Jidoka ignores the issue, and logs why, in each of these cases.

- The event has no actor.
- Someone took the label off after it went on.
- The actor may not write to the repository.
- The timeline has more than 20 pages (2,000 events), so Jidoka cannot be sure that it read the
  newest event.

When GitHub does not say what the actor may do, the issue waits for the next poll.

The label covers the title and body that the issue had when the label went on. If either changed
since, and the issue's author may not write to the repository, Jidoka starts nothing. It comments on
the issue to say so. Read the issue again, then take the label off and put it back on.

### What Jidoka does in GitHub Issues

Every comment that Jidoka posts carries an invisible HTML marker, `<!-- jidoka -->`. Jidoka never
takes its own comments for replies, even when `GH_TOKEN` belongs to a team member.

- **Pickup.** Jidoka makes sure that the issue is open and has the trigger label. It puts on
  `in_progress_label`, if set, and sets the issue's status to **In progress**. It posts a comment
  that says it started a job.
- **Pull request.** Jidoka sets the status to **In review**, and comments the pull request's link on
  the issue. `jidoka pr open` ends the pull request's body with `Closes #12`. The issue's Development
  sidebar then shows the pull request, and GitHub closes the issue when it merges into the default
  branch. Into another base branch, it writes `Part of #12`, which only links, and Jidoka closes the
  issue on merge.
- **Merge.** Jidoka takes off the trigger label and `in_progress_label`. It closes the issue as
  `completed`, which sets the status to **Done**, and posts a closing comment.
- **Closed.** When the pull request closes without a merge, Jidoka comments the pull request's link
  on the issue, and leaves the issue open.
- **No pull request.** The job can end with nothing to change, such as when requirements are
  missing. Jidoka takes off `in_progress_label` and keeps the trigger label. It sets the status back
  to **Todo**, and comments the job's result, so that a person can reply.
- **Failure.** Jidoka takes off `in_progress_label` and keeps the trigger label. It sets the status
  back to **Todo**, and comments the reason, so that a person can reply.
- **Follow-up comments.** Only a comment on the open issue with the trigger label counts as a
  [reply](trackers.md#what-jidoka-writes-back). Jidoka ignores comments on closed issues, on
  issues without the label, and on pull requests.
- **Cancel.** If someone takes the trigger label off, closes the issue or deletes it, Jidoka cancels
  the active job at the next poll. This holds whether the job runs or waits at a gate.

### Assignees

With `GH_TOKEN`, Jidoka adds `github.handle` to the issue's assignees at pickup, next to any that
the issue has. GitHub drops an assignee without push access, and gives no error. Jidoka checks, and
logs once when it cannot assign the account. The issue stays assigned when the job ends, so that the
closed issue records who did the work. The trigger label alone decides whether the issue is
Jidoka's.

GitHub assigns only people, Copilot and GitHub's partner agents, and never another GitHub App. With
`github.app`, the issue's status shows that it is Jidoka's, not an assignee. A `GH_TOKEN` for a
machine user is the only way to have Jidoka as the assignee.

### Issue statuses

GitHub's [issue statuses](https://docs.github.com/en/issues/tracking-your-work-with-issues/learning-about-issues/about-issue-statuses)
are in public preview. GitHub moves the status itself too, such as to **In progress** when a pull
request links the issue. When Jidoka sets the status that an issue has already, nothing changes. A
project whose Status field syncs with the issue's status follows it, and Jidoka needs no access to
the project.

## Limits

- **A repository with no statuses.** There the issue's status is empty and Jidoka sets none, so
  `in_progress_label` is the only sign of a running job.
- **A status that does not take.** GitHub ignores a status that the token may not set, such as in an
  archived or locked repository, and gives no error. Jidoka checks, and logs once when a status did
  not take. A status never fails a milestone.
