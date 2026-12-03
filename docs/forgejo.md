# Forgejo

Jidoka works on repositories on a Forgejo server the same way it works on GitHub: a job
clones the repository, pushes its branch, opens a pull request, waits for CI, merges, and PR
Steward fixes failed checks and conflicts. The control plane talks to Forgejo's REST API
directly; no CLI is needed on the control plane or the runners.

Jidoka targets Forgejo v11 and later. Any server that speaks Forgejo's API, such as
[Codeberg](https://codeberg.org), works.

## Set it up

### 1. Make a bot account

Create a Forgejo account just for Jidoka, such as `jidoka`. Give it write access to the
repositories Jidoka works on, and nothing else. Do not make it an admin of a repository: an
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
| `user` (read) | Look up the bot account runs commit as |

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
| `api_url` | The API root. Defaults to `https://<host>/api/v1` |
| `token_env` | The environment variable that holds the bot's access token. Required, and must not be empty |

`github.auto_merge` and `github.steward_retries` apply to every forge. `jidoka reload` applies
changes to `forges`, including a new token, with no restart.

Settings shows one check per server, which passes when the token signs in as `handle`, and
each repository's default branch, branch protection, and whether the bot is an admin.

### 4. Start a job

Name the repository by its host:

```sh
curl -sS -X POST http://127.0.0.1:7331/jidoka/run \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"key":"fix-1","vars":{"repo":"git.example.com/team/app"},"prompt":"Fix the toast position"}'
```

## How it works on Forgejo

Steps see `JIDOKA_FORGE_KIND=forgejo` and the API root in `JIDOKA_FORGE_API_URL`, and
`jidoka checkout`, `jidoka pr open` and `jidoka merge` use them. `GH_TOKEN` is not set on a
Forgejo job, so factory scripts that call `gh` work only on GitHub repositories.

- **Checks** are the commit statuses on the pull request's head commit, which is where Forgejo
  Actions reports. A `warning` status counts as passing.
- **Merging** pins the head commit the checks passed on, deletes the branch, and uses the first
  merge style the repository allows, in this order: merge commit, rebase, rebase with merge
  commit, squash, fast-forward only.
- **Branch updates** use the repository's default update style.
- **The tripwire** treats `.forgejo/workflows/` and `.gitea/workflows/` like
  `.github/workflows/`.

## Caveats

- **The token does not expire and is not scoped to one repository.** Every run gets the bot's
  own token, so a step can reach every repository the bot can, for as long as the token lives.
  Use a dedicated bot account that can reach only the listed repositories, and rotate the
  token yourself. On GitHub, a [GitHub App](github-app.md) gives each run a token for its own
  repository that lasts an hour.
- **No one-hour limit.** Because the token does not expire, long steps and long Docker or
  Kubernetes runs on Forgejo repositories are not capped at the GitHub App's one hour. With a
  GitHub App configured, a GitHub run whose step could outlive its token still fails when it
  starts.
- **Kubernetes runners** reach only the hosts their egress proxy allows. Add the Forgejo host
  (and the `api_url` host, if different) to `allowed_hosts` in `runner.yaml` and run
  `kubernetes install` again. See [Runners](runners.md).
- **Serve Forgejo at the root of its host.** Pull request links are `https://<host>/owner/name/pulls/<n>`,
  and git credentials are given only for `https://<host>/owner/name`.
- **Forgejo has no bot accounts**, so only the bot's own reviews are left out when Jidoka counts
  people's reviews.
- **Not yet supported:** Forgejo issues as a job source, signing in to the dashboard with
  Forgejo, and webhooks. Jidoka polls.
