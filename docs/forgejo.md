# Forgejo

Tsune works on repositories on a Forgejo server as it works on GitHub. A job clones the repository,
pushes its branch, opens a pull request, waits for CI and merges. PR Steward fixes failed checks and
conflicts. The control plane talks to Forgejo's REST API directly, so the control plane and the
runners need no CLI. Tsune targets Forgejo v11 and later. Any server that speaks Forgejo's API, such
as [Codeberg](https://codeberg.org), works.

## Set it up

Steps 1 to 4 connect a Forgejo server. Step 5 is optional, and starts jobs from Forgejo issues.
Steps 6 and 7 let Tsune check what each person may do on the server.

### 1. Make a bot account

Do not make the bot an admin of a repository. An admin can merge past branch protection, and
Settings warns when the bot is one.

1. Create a Forgejo account just for Tsune, such as `tsune`.
2. Give the account write access to the repositories that Tsune works on, and nothing else.

Runs commit as this account, with its email address. When it has none, they use
`<login>@noreply.<host>`.

### 2. Make an access token

1. Sign in as the bot, and open **Settings → Applications → Generate new token**.
2. Give the token the [scopes](#token-scopes) in the reference below.
3. Under **Repository and Organization Access**, choose **All**, or **Public only** if every
   repository is public. Forgejo cannot limit a token to a list of repositories, so the bot
   account's own access is what limits it.

### 3. Configure it

1. Put the token in an environment variable where the control plane runs, never in `config.yaml`:

   ```sh
   export FORGEJO_TOKEN=...
   ```

2. List the server under `forges` in `config.yaml`:

   ```yaml
   github:
     handle: tsune-bot
     repositories: [owner/name]

   forges:
     - host: git.example.com
       kind: forgejo
       handle: tsune
       repositories: [team/app, team/site]
       token_env: FORGEJO_TOKEN
       # api_url: https://git.example.com/api/v1
   ```

3. Run `tsune reload`. It applies changes to `forges` with no restart, a new token included.
4. Open **Settings → Integrations** in the web app. It shows Forgejo connected once every server's
   token signs in as `handle`. If a server refused the token, Home's Needs you names the server.

**Integrations → GitHub** shows each repository's default branch, its branch protection, and whether
the bot is an admin.

### 4. Start a job

1. Name the repository with its host:

   ```sh
   curl -sS -X POST http://127.0.0.1:7331/api/tsune.v1.JobService/CreateJob \
     -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     -d '{"key":"fix-1","repository":"git.example.com/team/app","prompt":"Fix the toast position"}'
   ```

### 5. Take work from issues (optional)

A team member who may write to the repository can hand Tsune an issue with a label, as with
[GitHub Issues](github-issues.md). [Issue trackers](trackers.md) has what the trackers share.

1. Add an `issues` block to the server's entry:

   ```yaml
   forges:
     - host: git.example.com
       kind: forgejo
       handle: tsune
       repositories: [team/app, team/site]
       token_env: FORGEJO_TOKEN
       issues: {}
       # issues:
       #   label: tsune
       #   in_progress_label: in-progress
       #   repositories: [team/app]
       #   pipeline: default
       #   poll_seconds: 60
       #   max_jobs_per_hour: 10
   ```

2. Create the trigger label, and `in_progress_label` if you set one, in each repository.
3. Run `tsune reload`. It applies changes to the `issues` block with no restart.
4. Do steps 6 and 7, so that Tsune knows who may hand it an issue.

Jobs from Forgejo issues show the source **Forgejo** in the web app.

### 6. Link your team's Forgejo accounts

People sign in to Tsune with GitHub, so Tsune knows their GitHub account but not their Forgejo
account. An admin links the Forgejo account.

1. Open **Settings → Team** in the web app.
2. In a member's **Forge accounts**, select **Link** beside the server.
3. Enter the member's Forgejo login. Tsune looks up the login with the bot's token.

The bot must be able to see the account. A private user that the bot cannot see cannot be linked.
**Settings → My account** shows each person the accounts linked to them.

### 7. Let Tsune see who may read and write

Tsune asks Forgejo whether a person may write code to a repository, and the bot needs no admin
rights for that. For a person's own repository, there is nothing to do. For an organization's
repository, a person's teams decide, and only someone in a team can see who is in it.

1. In the organization, look at each team that has access to the repository.
2. Choose the teams that have **read** access to pull requests or **write** access to anything.
   Leave out each team with **write** access to code.
3. Add the bot to each team that you chose. Forgejo lists that team's members next to the people
   who write code.

The bot gets what that team may do, which is never admin. Settings → Projects refuses a repository
that has such a team without the bot, and names the team. **Integrations → GitHub** warns about such
a repository in `config.yaml`.

## Reference

### Token scopes

| Scope | Used for |
| --- | --- |
| `repository` (read and write) | Clone and push, open, update and merge pull requests, read reviews and commit statuses |
| `issue` (read and write) | Read issues, post comments, create and set labels |
| `user` (read) | Look up the bot account that runs commit as |
| `organization` (read) | See who is in a team. Needed only when [step 7](#7-let-tsune-see-who-may-read-and-write) says so |

### Server settings

Each entry of `forges` has these keys:

| Key | Meaning |
| --- | --- |
| `host` | The server's host name, with a port if it uses one. Not `github.com`, which the `github` section sets. Each host appears once |
| `kind` | `forgejo` |
| `handle` | The bot account's login. The token must belong to it |
| `repositories` | Repositories on this server, as `owner/name`. Tsune stores them as `host/owner/name`. You can also add them on Settings → Projects |
| `review_bots` | The logins of the review bots on this server whose findings on a job's pull request start a fix run. None by default. See [Review comments and commands](pr-steward.md#review-comments) |
| `api_url` | The API root. Defaults to `https://<host>/api/v1`. Tsune follows no redirect to another address, so give the final one, such as the one with `https` |
| `token_env` | The environment variable that holds the bot's access token. Required, and must not be empty |
| `issues` | Starts jobs from labelled issues. Off unless set. See [Issue settings](#issue-settings) |

A project's `auto_merge` works the same on every forge, and `github.steward_retries` applies to all
forges.

### Issue settings

| Key | Meaning |
| --- | --- |
| `label` | The trigger label. Defaults to `tsune`. Create it in each repository |
| `in_progress_label` | A label on the issue while its job runs. Create it too. Optional |
| `repositories` | The repositories to watch, a subset of this server's `repositories`. Defaults to all of them |
| `pipeline` | The pipeline that the jobs run. Defaults to `server.default_pipeline`. A `pipeline:<name>` label on the issue overrides it, when someone who may write to the repository put it on |
| `poll_seconds` | How often Tsune reads the issues, in seconds. Minimum `10`, defaults to `60` |
| `max_jobs_per_hour` | The most jobs that the issues can start in an hour. Defaults to `10` |

A `base:<branch>` label on an issue
[chooses the base branch](trackers.md#choose-a-base-branch-per-issue) of its job.

### What steps see

Steps see `TSUNE_FORGE_KIND=forgejo`, and the API root in `TSUNE_FORGE_API_URL`. `tsune checkout`,
`tsune pr open` and `tsune merge` use them. `GH_TOKEN` is not set on a Forgejo job, so factory
scripts that call `gh` work only on GitHub repositories.

## How it works on Forgejo

- **Checks** are the commit statuses on the pull request's head commit, which is where Forgejo
  Actions reports. A `warning` status counts as passing.
- **A failed check's log** goes to the run that PR Steward starts. Forgejo gives out Forgejo Actions
  logs from v16. On an older server, or for another CI, the run gets only the status's description,
  such as "Failing after 1m".
- **Merging** pins the head commit that the checks passed on, and deletes the branch. It uses the
  first merge style that the repository allows, in this order: merge commit, rebase, rebase with
  merge commit, squash, fast-forward only.
- **Branch updates** merge the base into the branch, whatever update style the repository defaults
  to. The new head has the old head and the base as its parents. Only such a head counts as
  Tsune's own update, and only when the pull request's diff makes the same edits as before.
- **The tripwire** treats `.forgejo/workflows/` and `.gitea/workflows/` like `.github/workflows/`,
  and `.forgejo/actions/` and `.gitea/actions/` like `.github/actions/`.
- **Linked accounts** keep the account's numeric ID, which never changes, so a link survives a
  rename. A member has one account on each server, and an account belongs to one member.
- **Who may read and write.** Tsune shows a person the jobs of the repositories that their linked
  account may read, which needs nothing more of the bot. Someone in a team of
  [step 7](#7-let-tsune-see-who-may-read-and-write) counts as a reader. They count as a writer
  only when they are also in a team that writes code and that the bot is in.

### Issues on Forgejo

Tsune asks Forgejo what a person's linked account may do
([Who can hand Tsune an issue](trackers.md#who-can-hand-tsune-an-issue)).

- **Who put the label on.** Tsune reads the issue's timeline for the last time that the label went
  on. Only the account of a team member who may write to the repository starts a job. No job starts
  if the label last came off, the account is gone, or the timeline is too long to read.
- **Who wrote the issue.** Forgejo does not say when an issue's title or description changed, so an
  outsider could edit it after the label went on. Tsune starts a job by label only when the issue's
  author may write to the repository too. Otherwise it comments to say so. Start such a job in the
  web app, with the text that you read.
- **Renamed labels.** Forgejo's timeline shows a label by its current name, even for an event from
  before a rename. Anyone who can edit a repository's labels can rename them, so Tsune keeps the
  name of each label at every poll. A label put on before Tsune saw its current name does not count
  under that name, as the trigger or a `pipeline:<name>` or `base:<branch>` label. Someone who may
  write to the repository must put it on again. A label created, put on and renamed between two polls, before
  Tsune saw it, still counts.
- **Replies.** Tsune's own comments end with `<!-- tsune -->`. That is how it tells them from
  [replies](trackers.md#what-tsune-writes-back).
- **Claiming the issue.** When a job starts, Tsune adds the bot's `handle` to the issue's assignees,
  next to any that it has. It leaves the bot there when the job ends. Forgejo assigns only an account
  with write access to the repository, which the bot needs anyway. Tsune logs once when it cannot
  assign the bot. The label alone decides whether the issue is Tsune's.
- **Writing back.** Tsune comments when it starts, links the pull request, and says why a job failed
  or ended with no change. When the pull request merges, Tsune takes its labels off and closes the
  issue. `tsune pr open` also ends the pull request's body with `Closes #12`. The issue's timeline
  then shows the pull request, and Forgejo closes the issue on merge.
- **Taking the issue back.** Removing the label, closing the issue or deleting it cancels a running
  job.

## Caveats

- **Agents outside Tsune** get no token for Forgejo. They read
  [through the control plane](other-agents.md#3-set-up-git-for-forgejo).
- **The token does not expire, and is not limited to one repository.** Every run gets the bot's own
  token, so a step can reach every repository that the bot can, for as long as the token lives. Use
  a dedicated bot account that can reach only the listed repositories, and rotate the token
  yourself. On GitHub, a [GitHub App](github-app.md) gives each run a token for its own repository
  that lasts an hour.
- **A home repository is not read-only here.** Forgejo gives Tsune no narrower token, so a run
  reads its project's [home repository](home-repository.md) with the bot's own token. A step can
  write there wherever the bot can. If no job works in the home repository, give the bot read access
  to it only. A job in a home repository reads its
  [projects](home-repository.md#the-projects-of-a-home-repository) with the bot's token too, which
  can write to them, because jobs work in them.
- **Agents can push.** Forgejo gives Tsune no token that only reads, so a run's agents keep the
  bot's token. The forge takes a push, a comment or a merge that an agent makes itself. On GitHub,
  agents get a token that only reads
  ([Which token an agent gets](credentials.md#which-token-an-agent-gets)). Here, three things hold an
  agent's change back: the [push guard](push-guard.md) in `tsune push`, the tripwire, and
  the branch rules that you set on the repository.
- **No one-hour limit.** The token does not expire, so long steps and long Docker or Kubernetes runs
  on Forgejo repositories have no cap of one hour. With a GitHub App, a GitHub run whose step could
  outlive its token still fails when it starts.
- **A flaky or cancelled check never runs again.** Forgejo's API has no call that runs an Actions job
  again, so PR Steward leaves the pull request for a person
  ([Why a check failed](pr-steward.md#check-causes)).
- **No project boards.** Forgejo has no API for project boards yet, so `in_progress_label` is the
  only sign of a running job.
- **Kubernetes runners** reach only the hosts that their egress proxy allows. Add the Forgejo host,
  and the `api_url` host if it differs, to `allowed_hosts` in `runner.yaml`. Then run
  `kubernetes install` again ([Runners](runners.md)).
- **Serve Forgejo at the root of its host.** Pull request links are
  `https://<host>/owner/name/pulls/<n>`, and Tsune gives git credentials only for
  `https://<host>/owner/name`.
- **Forgejo has no bot accounts.** When Tsune counts people's reviews, it leaves out only the bot's
  own reviews.
- **Not yet supported:** sign-in to the dashboard with Forgejo, and webhooks. Tsune polls.
