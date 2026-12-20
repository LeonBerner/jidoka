# Start jobs from Linear

Jidoka is a user in Linear. When an allowed person delegates an issue to the Jidoka
app, Jidoka starts a job in the repository that the issue's project or team maps to. Linear records
the app as the issue's delegate and keeps the person as its assignee. You can also assign the
issue to the app directly. [Issue trackers](trackers.md) describes what Linear, GitHub
Issues and Forgejo issues share: one job per issue, replies, a pipeline per issue, and polling.

## Set it up

This takes about ten minutes. You must be a Linear workspace admin. For the initial
credentials, you must be able to set environment variables on the control plane. Later edits
to the `linear` section of `config.yaml` apply live with `jidoka reload`.

Jidoka signs in to Linear as its own app, with the app's client ID and secret. It gets an
access token with them when it starts. It gets a new token before that token expires, so
nobody has to renew anything by hand. Linear's tokens last 30 days.

### 1. Make the Linear app

In Linear, open **Settings → API → Applications** and choose **New application**. Fill in
the form:

| Field | Value |
| --- | --- |
| Application name | `Jidoka`. People see this name when they assign it an issue |
| Developer name | Your name or your team's |
| Developer URL | Any page about your Jidoka, such as your repository's URL |
| Redirect URIs | Leave blank. Jidoka does not use the OAuth redirect flow |
| Public | Off. Only your workspace uses the app |
| Client credentials | On. This is how Jidoka gets its own tokens |
| Webhooks | Off. Jidoka polls Linear, so nothing calls it from outside |

Save the app. Linear shows its **Client ID** and **Client secret**. Copy both now.

### 2. Give the control plane the client ID and secret

Set `LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET` where the control plane runs. Never put
them in `config.yaml`, which can live in git. Startup fails if you put them there.

- **On a VM**, add them to `/etc/jidoka/control-plane.env`, next to `GH_TOKEN`. The
  systemd unit reads that file. See [VM deployment](vm-deployment.md).

  ```sh
  LINEAR_CLIENT_ID=<the client ID>
  LINEAR_CLIENT_SECRET=<the client secret>
  ```

- **On your own machine**, put the same two lines in a `.env` file in the directory that you
  run `jidoka start` from. Add `.env` to that directory's `.gitignore` before you write the
  secret into it. Jidoka does not read `.env` itself, so load it into the shell first:

  ```sh
  echo .env >> .gitignore
  set -a; . ./.env; set +a
  jidoka start
  ```

Treat the secret like a password. Anyone with it can act as Jidoka in your Linear
workspace.

### 3. Find the user IDs

Jidoka needs two kinds of Linear user ID: the app's own ID, and the IDs of the people who
are allowed to send it work.

**The app's ID.** Ask Linear for a token with the client credentials, then ask who that
token is:

```sh
token=$(curl -s https://api.linear.app/oauth/token \
  -d grant_type=client_credentials -d scope=read,write,app:assignable,app:mentionable \
  -d client_id="$LINEAR_CLIENT_ID" -d client_secret="$LINEAR_CLIENT_SECRET" \
  | python3 -c 'import json, sys; print(json.load(sys.stdin)["access_token"])')
curl -s https://api.linear.app/graphql \
  -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
  -d '{"query": "{ viewer { id name } }"}'
```

The `id` it returns is `app_user_id`.

Ask for all four scopes. Without `app:assignable` and `app:mentionable`, Linear refuses to
let anyone delegate or assign an issue to the app.

A token that you get this way revokes the app's previous token. If a control plane already
runs with these credentials, it gets a new token on its next poll. But a second control plane
that shares the same client ID and secret will keep taking the token from the first one. Give
each control plane its own Linear app.

**People's IDs.** Use the same token to list everyone in the workspace:

```sh
curl -s https://api.linear.app/graphql \
  -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
  -d '{"query": "{ users { nodes { id name email } } }"}'
```

Pick out the `id` of each person who may send Jidoka work. These go in `allowed_users`.

### 4. Add the `linear` section

Add a `linear` section to `config.yaml`. Each repository that it names must be connected: in
`github.repositories`, or added in **Settings → Projects**.

```yaml
linear:
  app_user_id: <the app's user ID>
  allowed_users:
    - <your Linear user ID>
  projects:
    Jidoka: owner/jidoka
    Airtime: owner/airtime
  teams:
    ENG: owner/name
```

| Key | Meaning |
| --- | --- |
| `app_user_id` | The Jidoka app's Linear user. Delegating or assigning an issue to it starts a job |
| `allowed_users` | The Linear user IDs who may start jobs. Jidoka ignores a delegation or assignment by anyone else |
| `pipeline` | The default pipeline that Linear jobs use. Defaults to `server.default_pipeline`. Cannot declare required [pipeline inputs](factory.md#pipeline-inputs) (inputs with no `default:`). A `pipeline:<name>` label overrides it for one issue |
| `projects` | Linear project, by name or ID, to repository. Names match in any case. Each repository must be in `github.repositories` or **Settings → Projects** |
| `teams` | Linear team key to repository, for issues whose project is not in `projects`. Each repository must be in `github.repositories` or **Settings → Projects** |
| `poll_interval` | Time between polls. Defaults to `60s`, and must be at least `10s` |
| `max_jobs_per_hour` | The most jobs Linear can start in any hour. Defaults to 20 |

Set `projects`, `teams` or both. Startup stops in any of these cases:

- Only one of `LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET` is set.
- No credentials are set.
- `app_user_id` or `allowed_users` is empty.
- A project's or team's repository is not connected.
- The pipeline does not exist.
- The pipeline declares required inputs with no `default:`.

### 5. Check that it works

1. If you just added or changed `LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET` in the
   environment, restart the control plane so that it reads them. After the control plane loads
   the credentials, later edits to the `linear` section in `config.yaml` apply live with
   `jidoka reload`, without a restart. These edits cover `projects`, `teams`, `allowed_users`,
   `pipeline`, `poll_interval` and `max_jobs_per_hour`. Open
   **Settings → Integrations → Linear** in the web app. Check that it says **On** and lists your
   teams.
2. In Linear, make a small test issue in a connected team, such as "Add a sentence to the
   README saying hello". Delegate or assign it to Jidoka.
3. Within a minute, the issue moves to **In Progress** and Jidoka comments that it is
   working on it. The job shows on the web app's Jobs page.

If nothing happens, read the control plane's log. A wrong client ID or secret shows as
`linear: get an access token from the client credentials: ...` on each poll. Jidoka logs and
ignores an issue that someone outside `allowed_users` assigned.

### Renewing the token

Jidoka keeps the token in memory. It gets a new token an hour before the old one expires,
and each time it restarts. If Linear turns a token down before then, with a 401, Jidoka gets a
new one once and sends the request again. Jidoka writes nothing to disk.

### Using a fixed token instead

`LINEAR_API_TOKEN` still works. Set it to an access token, or to a personal API key that
starts with `lin_api_`, in place of the client ID and secret. Jidoka uses it as it is and
cannot renew it. So when it expires, polling stops until you set a new one. If both are set,
the client ID and secret win.

## Which repository a job runs in

1. The issue's project, if `projects` names it by ID or by name.
2. Otherwise the issue's team, if `teams` names it.
3. Otherwise no job starts. Jidoka logs why, and it comments on the issue that its project
   and team map to no repository. It comments once each time someone hands the issue to it, not
   on every edit.

## What Jidoka does in Linear

- **Pickup.** The issue moves to **In Progress**, or the team's first started state if it
  has none by that name, and Jidoka comments that it is working on it. An issue already in a
  started state, such as **In Review** when a reply runs the job again, stays where it is.
  The app is already the issue's delegate or assignee, which is how Linear shows that the issue
  is Jidoka's.
- **Pull request.** The issue moves to the team's started state named **In Review**, if it has
  one, and Jidoka comments the pull request's link on it. A team with no such state keeps the
  issue where it is. `jidoka pr open` ends
  the pull request's body with `Fixes ENG-123`. So where the repository is connected to
  Linear's GitHub integration, the issue links the pull request and moves on merge.
- **Merge.** When the pull request merges, the issue moves to **Done**, or the team's first
  completed state.
- **Closed.** When the pull request closes without merging, Jidoka comments on the issue
  and leaves its state alone.
- **No pull request.** The job can end with nothing to change, such as for an issue that does
  not have what the agent needs. Then the issue moves back to **Todo**, with the job's result as
  a comment. The implement agent first checks that it can do the issue in the repository. When
  it cannot, it says what it needs instead of guessing.
- **Failure.** The issue moves back to **Todo**, or the team's first unstarted state, with a
  comment that gives the reason.
- **Cancel.** Jidoka cancels the job on the next poll, whether it is running or waiting at a
  gate, in two cases. One is when someone removes Jidoka as the issue's delegate and Jidoka is
  not the assignee either. The other is when someone moves the issue out of every started state.
  A move to another started state, such as **In Review**, does not cancel the job.

## Who handed over the issue

Jidoka reads who delegated or assigned the issue from the issue's history. Jidoka ignores and
logs a delegation or assignment by anyone outside `allowed_users`, or by someone it cannot find. A delegation
that an integration or a Linear automation made names no person, so it starts nothing. Delegate
the issue yourself.
