# Start jobs from Linear

Jidoka can start a job from a Linear issue. Jidoka is a user in Linear. An allowed person
delegates an issue to the Jidoka app. Jidoka then starts a job in the repository that the issue's
project or team maps to. Linear records the app as the issue's delegate, and keeps the person as its
assignee. An issue assigned to the app directly starts a job too.

[Issue trackers](trackers.md) has what Linear, GitHub Issues and Forgejo issues share: one job for
each issue, replies, a pipeline for each issue, and polling.

## Set it up

Setup takes about ten minutes. You must be a Linear workspace admin. You must also be able to set
environment variables where the control plane runs, for the first credentials. Later changes to the
`linear` section of `config.yaml` apply with `jidoka reload`.

Jidoka signs in to Linear as its own app, with the app's client ID and secret. Nobody has to renew a
token by hand ([Linear's tokens](#linears-tokens)).

### Make the Linear app

1. In Linear, open **Settings → API → Applications**, and choose **New application**.
2. Fill in the form with the values in the table below.
3. Save the app. Linear shows its **Client ID** and **Client secret**.
4. Copy both now.

| Field | Value |
| --- | --- |
| Application name | `Jidoka`. People see this name when they assign it an issue |
| Developer name | Your name or your team's |
| Developer URL | Any page about your Jidoka, such as your repository's URL |
| Redirect URIs | Leave blank. Jidoka does not use the OAuth redirect flow |
| Public | Off. Only your workspace uses the app |
| Client credentials | On. This is how Jidoka gets its own tokens |
| Webhooks | Off. Jidoka polls Linear, so nothing calls it from outside |

### Give the control plane the client ID and secret

Treat the secret like a password. Anyone with it can act as Jidoka in your Linear workspace.
`LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET` never go in `config.yaml`, which can live in git.
Startup fails if you put them there.

On a VM, do this step:

1. Add the two variables to `/etc/jidoka/control-plane.env`, next to `GH_TOKEN`. The systemd unit
   reads that file ([VM deployment](vm-deployment.md)).

   ```sh
   LINEAR_CLIENT_ID=<the client ID>
   LINEAR_CLIENT_SECRET=<the client secret>
   ```

On your own machine, do these steps instead:

1. In the directory that you run `jidoka start` from, add `.env` to `.gitignore`, before you write
   the secret.
2. Put the same two lines in a `.env` file in that directory.
3. Load `.env` into the shell, and start Jidoka. Jidoka does not read `.env` itself.

   ```sh
   echo .env >> .gitignore
   set -a; . ./.env; set +a
   jidoka start
   ```

### Find the user IDs

Jidoka needs two kinds of Linear user ID: the app's own ID, and the IDs of the people who may send it
work.

Getting a token this way revokes the app's previous token. A control plane that already runs with
these credentials gets a new token at its next poll. A second control plane with the same client ID
and secret keeps taking the token from the first. Give each control plane its own Linear app.

1. Get a token with the client credentials, and ask Linear whose token it is:

   ```sh
   token=$(curl -s https://api.linear.app/oauth/token \
     -d grant_type=client_credentials -d scope=read,write,app:assignable,app:mentionable \
     -d client_id="$LINEAR_CLIENT_ID" -d client_secret="$LINEAR_CLIENT_SECRET" \
     | python3 -c 'import json, sys; print(json.load(sys.stdin)["access_token"])')
   curl -s https://api.linear.app/graphql \
     -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
     -d '{"query": "{ viewer { id name } }"}'
   ```

   The `id` that it returns is `app_user_id`. Ask for all four scopes. Without `app:assignable` and
   `app:mentionable`, Linear lets nobody delegate or assign an issue to the app.
2. List everyone in the workspace with the same token:

   ```sh
   curl -s https://api.linear.app/graphql \
     -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
     -d '{"query": "{ users { nodes { id name email } } }"}'
   ```

3. Write down the `id` of each person who may send Jidoka work. These go in `allowed_users`.

### Add the `linear` section

1. Make sure that each repository you will name is connected: in `github.repositories`, or added on
   **Settings → Projects**.
2. Add a `linear` section to `config.yaml`. Set `projects`, `teams` or both:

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

### Check that it works

1. If you added or changed `LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET`, restart the control plane,
   so that it reads them. Otherwise run `jidoka reload`.
2. Open **Settings → Integrations → Linear** in the web app. It must say **On**, and list your teams.
3. In Linear, make a small test issue in a connected team. Give it a title such as "Add a sentence
   to the README saying hello".
4. Delegate or assign the issue to Jidoka. Within a minute, the issue moves to **In Progress**, and
   Jidoka comments that it works on it.
5. Open the web app's Jobs page. The job shows there.

If nothing happens, read the control plane's log:

| Log | Cause |
| --- | --- |
| `linear: get an access token from the client credentials: ...` on each poll | The client ID or secret is wrong |
| The issue is logged and ignored | Someone outside `allowed_users` assigned it |

## Use a fixed token instead

`LINEAR_API_TOKEN` works in place of the client ID and secret. Jidoka uses the token as it is and
cannot renew it. When the token expires, polling stops until you set a new one. If both are set, the
client ID and secret win.

1. Set `LINEAR_API_TOKEN` where the control plane runs. Its value is an access token, or a personal
   API key that starts with `lin_api_`.
2. Restart the control plane.

## Settings

The `linear` section is off unless `linear.projects` or `linear.teams` is set. Once the credentials
are loaded, `jidoka reload` applies changes to every key with no restart.

| Key | Meaning |
| --- | --- |
| `app_user_id` | The Jidoka app's Linear user. An issue delegated or assigned to it starts a job |
| `allowed_users` | The Linear user IDs who may start jobs. Jidoka ignores a delegation or an assignment by anyone else |
| `pipeline` | The default pipeline for Linear jobs. Defaults to `server.default_pipeline`. It cannot declare required [pipeline inputs](pipelines.md#pipeline-inputs), which are inputs with no `default:`. A `pipeline:<name>` label [overrides it](trackers.md#choose-a-pipeline-per-issue) for one issue |
| `projects` | A Linear project, by name or ID, to a repository. Names match in any case. Each repository must be in `github.repositories` or on **Settings → Projects** |
| `teams` | A Linear team key to a repository, for issues whose project is not in `projects`. Each repository must be in `github.repositories` or on **Settings → Projects** |
| `poll_interval` | The time between polls. Defaults to `60s`, and must be at least `10s` |
| `max_jobs_per_hour` | The most jobs that Linear can start in any hour. Defaults to 20 |

Startup stops in each of these cases:

- Only one of `LINEAR_CLIENT_ID` and `LINEAR_CLIENT_SECRET` is set, or no credentials are set.
- `app_user_id` or `allowed_users` is empty.
- The repository of a project or a team is not connected.
- The pipeline does not exist, or declares required inputs with no `default:`.
- `app_user_id`, `allowed_users` or `pipeline` is set, but `projects` and `teams` are not.

## Which repository a job runs in

Jidoka takes the first rule that matches the issue:

| Order | Rule |
| --- | --- |
| First | The issue's project, if `projects` names it by ID or by name |
| Second | The issue's team, if `teams` names it |
| Last | No job starts. Jidoka logs why, and comments on the issue that its project and team map to no repository |

Jidoka posts that comment once each time that the issue is handed to it, not at every edit.

## How it works

### Linear's tokens

Jidoka gets an access token with the client ID and secret when it starts. Linear's tokens last 30
days. Jidoka keeps the token in memory, and writes nothing to disk. It gets a new token an hour
before the old one expires, and each time that it restarts. If Linear refuses a token before then,
with a 401, Jidoka gets a new one once and sends the request again.

### Who handed over the issue

Jidoka reads who delegated or assigned the issue from the issue's history. It ignores, and logs, a
handover by anyone outside `allowed_users` or by someone it cannot find. A delegation that an
integration or a Linear automation made names no person, so it starts nothing. Delegate the issue
yourself.

### What Jidoka does in Linear

- **Pickup.** The issue moves to **In Progress**, or to the team's first started state if it has no
  state of that name. Jidoka comments that it works on the issue. An issue in a started state
  already stays where it is, such as **In Review** when a reply runs the job again. The app is
  already the issue's delegate or assignee, which is how Linear shows that the issue is Jidoka's.
- **Pull request.** The issue moves to the team's started state named **In Review**, if it has one,
  and Jidoka comments the pull request's link on it. A team with no such state keeps the issue
  where it is. `jidoka pr open` ends the pull request's body with `Fixes ENG-123`. Where the
  repository is connected to Linear's GitHub integration, the issue links the pull request and
  moves on merge.
- **Merge.** The issue moves to **Done**, or to the team's first completed state.
- **Closed.** When the pull request closes without a merge, Jidoka comments on the issue and leaves
  its state alone.
- **No pull request.** The job can end with nothing to change, such as for an issue that is missing
  what the agent needs. The issue moves back to **Todo**, with the job's result as a comment. The
  implement agent first checks that it can do the issue in the repository. When it cannot, it says
  what it needs, and does not guess.
- **Failure.** The issue moves back to **Todo**, or to the team's first unstarted state, with a
  comment that gives the reason.
- **Cancel.** Jidoka cancels the job at the next poll if someone removes Jidoka as the issue's
  delegate when it is not the assignee either. It also cancels the job when someone moves the issue
  out of every started state. A move to another started state, such as **In Review**, does not
  cancel. This holds whether the job runs or waits at a gate.
