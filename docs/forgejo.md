# Forgejo

Jidoka works on repositories on a Forgejo server the same way it works on GitHub. A job clones
the repository, pushes its branch, opens a pull request, waits for CI and merges. PR Steward
fixes failed checks and conflicts. The control plane talks to Forgejo's REST API directly. The
control plane and the runners need no CLI.

Jidoka targets Forgejo v11 and later. Any server that speaks Forgejo's API, such as
[Codeberg](https://codeberg.org), works.

## Set it up

### 1. Make a bot account

Create a Forgejo account just for Jidoka, such as `jidoka`. Give it write access to the
repositories that Jidoka works on, and nothing else. Do not make it an admin of a repository: an
admin can merge past branch protection, and Settings warns when it is one.

Runs commit as this account, with its email address (or `<login>@noreply.<host>` when it has
none).

### 2. Make an access token

Sign in as the bot and open **Settings → Applications → Generate new token**. Give it these
scopes:

| Scope | Used for |
| --- | --- |
| `repository` (read and write) | Clone and push, open, update and merge pull requests, read reviews and commit statuses |
| `issue` (read and write) | Read issues, post comments, create and set labels |
| `user` (read) | Look up the bot account that runs commit as |
| `organization` (read) | See who is in a team. Needed only when [step 7](#7-let-jidoka-see-who-may-read-and-write) says so |

Under **Repository and Organization Access**, choose **All**, or **Public only** if every
repository is public. Forgejo cannot limit a token to a list of repositories, so the bot
account's own access is what limits it.

### 3. Configure it

Put the token in an environment variable where the control plane runs, never in
`config.yaml`:

```sh
export FORGEJO_TOKEN=...
```

Then list the server under `forges`:

```yaml
github:
  handle: jidoka-bot
  repositories: [owner/name]

forges:
  - host: git.example.com
    kind: forgejo
    handle: jidoka
    repositories: [team/app, team/site]
    token_env: FORGEJO_TOKEN
    # api_url: https://git.example.com/api/v1
```

| Key | Meaning |
| --- | --- |
| `host` | The server's host name, with a port if it uses one. Not `github.com`, which the `github` section configures. Each host appears once |
| `kind` | `forgejo` |
| `handle` | The bot account's login. The token must belong to it |
| `repositories` | Repositories on this server, as `owner/name`. Jidoka stores them as `host/owner/name`. You can also add them on Settings → Projects |
| `review_bots` | Logins of the review bots on this server whose findings on a job's pull request start a fix run. None by default. See [Review comments and commands](factory.md#review-comments-and-commands) |
| `api_url` | The API root. Defaults to `https://<host>/api/v1` |
| `token_env` | The environment variable that holds the bot's access token. Required, and must not be empty |

A project's `auto_merge` works the same on every forge, and `github.steward_retries` applies to
all of them. `jidoka reload` applies changes to `forges`, including a new token, with no restart.

**Settings → Integrations** shows Forgejo connected once every server's token signs in as
`handle`. Home's Needs you says which server refused a token. **Integrations → GitHub** shows each repository's default branch, branch
protection, and whether the bot is an admin.

### 4. Start a job

Name the repository by its host:

```sh
curl -sS -X POST http://127.0.0.1:7331/api/jidoka.v1.JobService/CreateJob \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"key":"fix-1","repository":"git.example.com/team/app","prompt":"Fix the toast position"}'
```

### 5. Take work from issues (optional)

Add an `issues` block to the server's entry. Then a team member who can write to the repository
can hand Jidoka an issue: they put a label on it, as with [GitHub Issues](github-issues.md).
[Issue trackers](trackers.md) describes what the trackers share.

```yaml
forges:
  - host: git.example.com
    kind: forgejo
    handle: jidoka
    repositories: [team/app, team/site]
    token_env: FORGEJO_TOKEN
    issues: {}
    # issues:
    #   label: jidoka
    #   in_progress_label: in-progress
    #   repositories: [team/app]
    #   pipeline: default
    #   poll_seconds: 60
    #   max_jobs_per_hour: 10
```

An admin links each person's Forgejo account in **Settings → Team**. Jidoka asks Forgejo what that
account can do ([who can hand Jidoka an issue](trackers.md#who-can-hand-jidoka-an-issue)).

| Key | Meaning |
| --- | --- |
| `label` | The trigger label. Defaults to `jidoka`. Create it in each repository |
| `in_progress_label` | Optional label on the issue while its job runs. Create it too |
| `repositories` | A subset of this server's `repositories` to watch. Defaults to all of them |
| `pipeline` | The pipeline that the jobs run. Defaults to `server.default_pipeline`. A `pipeline:<name>` label on the issue overrides it when someone who can write to the repository put the label on |
| `poll_seconds` | How often Jidoka reads the issues. Minimum `10`, defaults to `60` |
| `max_jobs_per_hour` | The most jobs that the issues can start in an hour. Defaults to `10` |

- **Who labelled it.** Jidoka reads the issue's timeline for the last time the label went on.
  Only the account of a team member who can write to the repository starts a job. No job starts
  if the label last came off, the account is gone, or the timeline is too long to read.
- **Who wrote it.** Forgejo does not say when an issue's title or description changed, so an
  outsider could edit it after the label went on. Jidoka starts a job by label only when the
  issue's author can write to the repository too. Otherwise Jidoka comments to say so. Start such a
  job in the web app, with the text you have read.
- **Renamed labels.** Forgejo's timeline shows a label by its current name, even for an event
  from before a rename. Anyone who can edit a repository's labels can rename them. So Jidoka
  keeps the name that each label has every time it polls. A label put on before Jidoka saw it
  take its current name does not count under that name, as the trigger or as a
  `pipeline:<name>` label. Someone who can write to the repository puts it on again. A label
  created, put on and renamed between two polls, before Jidoka has seen it, still counts.
- **Replies.** Jidoka's own comments end with `<!-- jidoka -->`, which is how it tells them
  from [replies](trackers.md#what-jidoka-writes-back).
- **Claiming it.** When a job starts, Jidoka adds the bot's `handle` to the issue's assignees,
  next to any that the issue has. Jidoka leaves it there when the job ends. Forgejo assigns only
  an account with write access to the repository, which the bot needs anyway. Jidoka logs once
  when it cannot assign the bot. The label alone still decides whether the issue is Jidoka's.
- **Writing back.** Jidoka comments when it starts, links the pull request, and says why a
  job failed or ended with no change. Forgejo has no API for project boards yet, so
  `in_progress_label` is the only sign of a running job. When the pull request merges, Jidoka
  takes its labels off the issue and closes the issue. `jidoka pr open` also ends the pull request's body with `Closes #12`,
  so the issue's timeline shows the pull request and Forgejo closes the issue on merge.
- **Taking it back.** Removing the label, closing the issue or deleting it cancels a running
  job.

Jobs from Forgejo issues show the source **Forgejo** in the web app. `jidoka reload` applies
changes to the `issues` block with no restart.

### 6. Link your team's Forgejo accounts

People sign in to Jidoka with GitHub, so Jidoka knows their GitHub account but not their
Forgejo one. An admin links it in **Settings → Team**: **Link** beside the server in a member's
**Forge accounts**, then their Forgejo login. Jidoka looks the login up with the bot's token. It
keeps the account's numeric ID, which never changes, so the link survives a rename. A member has
one account on each server, and an account belongs to one member. The bot must be able to see
the account: an admin cannot link a private user that the bot cannot see. **Settings → My account** shows each
person the accounts linked to them.

### 7. Let Jidoka see who may read and write

Jidoka shows a person the jobs of the repositories that their linked account can read. That needs nothing
more of the bot.

Jidoka asks Forgejo whether a person can write code to a repository. The bot needs no admin rights
for that. For a person's own repository there is nothing to do.

For an organization's repository, look at its teams. Add the bot to each team that has access to
the repository without **write** access to code, but with **read** access to pull requests or
**write** access to anything. Forgejo lists that team's members next to the people who write code.
Only someone in a team can see who is in it. The bot gets what that team can do, which is never
admin.

Settings → Projects refuses a repository with such a team that the bot is not in, and names the
team.
**Integrations → GitHub** warns about one listed in `config.yaml`.

Someone in such a team counts as a reader, unless they are also in a team that writes code and that
the bot is in.

## How it works on Forgejo

Steps see `JIDOKA_FORGE_KIND=forgejo` and the API root in `JIDOKA_FORGE_API_URL`.
`jidoka checkout`, `jidoka pr open` and `jidoka merge` use them. A Forgejo job has no `GH_TOKEN`,
so factory scripts that call `gh` work only on GitHub repositories.

- **Checks** are the commit statuses on the pull request's head commit, which is where Forgejo
  Actions reports. A `warning` status counts as passing.
- **A failed check's log** goes to the run that PR Steward starts. Forgejo gives out Forgejo Actions logs
  from v16. On an older server, or for another CI, the run gets only the status's description, such as
  "Failing after 1m".
- **A flaky or cancelled check** never runs again. Forgejo's API has no call that runs an
  Actions job again, so PR Steward leaves the pull request for a person
  ([Why a check failed](factory.md#why-a-check-failed)).
- **Merging** pins the head commit that the checks passed on, and deletes the branch. It uses the
  first merge style that the repository allows, in this order: merge commit, rebase, rebase with
  merge commit, squash, fast-forward only.
- **Branch updates** merge the base into the branch, whatever update style the repository
  defaults to. So the new head has the old head and the base as its parents. Only such a head
  counts as Jidoka's own update, and only when the pull request's diff makes the same edits as
  before.
- **The tripwire** treats `.forgejo/workflows/` and `.gitea/workflows/` like
  `.github/workflows/`.

## Caveats

- **The token does not expire and is not scoped to one repository.** Every run gets the bot's
  own token. So a step can reach every repository that the bot can reach, for as long as the
  token lives. Use a dedicated bot account that can reach only the listed repositories, and
  rotate the token yourself. On GitHub, a [GitHub App](github-app.md) gives each run a token for its own
  repository that lasts an hour.
- **A home repository is not read-only here.** Forgejo gives Jidoka no narrower token. So a run
  reads its project's [home repository](configuration.md#home-repositories) with the bot's own
  token, and a step can write there wherever the bot can. If no job works in the home repository,
  give the bot read access to it only. A job in a home repository reads its
  [projects](factory.md#the-projects-of-a-home-repository) with the bot's token too. That token
  can write to the projects, because jobs work in them.
- **Agents can push.** Forgejo gives Jidoka no token that only reads. So a run's agents keep the
  bot's token, and the forge would take a push, a comment or a merge that an agent makes itself. On
  GitHub, agents get a token that only reads
  ([Which token an agent gets](credentials.md#which-token-an-agent-gets)). Here the
  [push guard](factory.md#push-guard) in `jidoka push`, the tripwire and the branch rules you set
  on the repository are what hold an agent's change back.
- **No one-hour limit.** Because the token does not expire, long steps and long Docker or
  Kubernetes runs on Forgejo repositories have no cap at the GitHub App's one hour. With a
  GitHub App configured, a GitHub run whose step could outlive its token still fails when it
  starts.
- **Kubernetes runners** reach only the hosts their egress proxy allows. Add the Forgejo host
  (and the `api_url` host, if different) to `allowed_hosts` in `runner.yaml` and run
  `kubernetes install` again. See [Runners](runners.md).
- **Serve Forgejo at the root of its host.** Pull request links are
  `https://<host>/owner/name/pulls/<n>`, and Jidoka gives git credentials only for
  `https://<host>/owner/name`.
- **Forgejo has no bot accounts**, so when Jidoka counts people's reviews, it leaves out only the
  bot's own reviews.
- **Not yet supported:** signing in to the dashboard with Forgejo, and webhooks. Jidoka polls.
