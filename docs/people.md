# People and tokens

People reach Tsune with a token, or by signing in with GitHub. Programs and runners reach it with a
token. Use the `tsune token`, `tsune invite` and `tsune user` commands to give each person and
program the access that it needs, and to take it away.

These commands open the database directly, SQLite or `DATABASE_URL`, so they work before the server
starts.

## Make a token

1. Choose the kind of token from the [token kinds](#token-kinds).
2. Run the command for that kind:

   ```sh
   tsune token create <name>                # full operator token: web app, API and CLI
   tsune token create <name> --scope run    # scoped bot token: list, inspect, run, approve, deny and cancel jobs
   tsune token create <name> --scope read   # read-only bot token: list and inspect jobs
   tsune token create <name> --runner       # runner token: take runs and report on them
   tsune token create <name> --forge-read owner/name --for <login>   # forge access token: read as that person
   ```

   The command prints the token's secret.

## Revoke a token

1. Run `tsune token list` to find the token's name.
2. Run `tsune token revoke <name>`.
   Revoking a token ends its active sessions.

## Replace the token for the commands on this machine

1. Run `tsune token revoke local-commands`. If `tsune token list` shows a later name, such as
   `local-commands-2`, revoke that one.
2. Delete `~/.tsune/state/commands.token`.
3. Restart `tsune start`. It makes a new token.

To have no such token, do only the first step. Then `tsune start` prints a warning and makes none.

## Get a token file with PostgreSQL

On one machine, use the state folder. The commands look there, so they need no `TSUNE_TOKEN`:

1. Start the control plane with the file:

   ```sh
   tsune start --commands-token-file ~/.tsune/state/commands.token
   ```

2. Run a command, such as `tsune reload`.

If `config.yaml` is in another folder, name the `state/commands.token` beside it, and pass `--config` to each
command.

In [the container of Tsune](docker.md):

1. Add `-e DATABASE_URL="<url>"` to the `docker run` command, and add the flag after the name of the image:

   ```sh
   ghcr.io/leonberner/tsune --commands-token-file=/data/state/commands.token
   ```

2. Run a command in the container:

   ```sh
   docker exec tsune tsune reload
   ```

In a pod, with the files of `deploy/kubernetes/control-plane`:

1. Set `DATABASE_URL` in the `env` of the container `tsune`, from a Secret.
2. Give that container the flag. The file is on the volume `tsune-state`, which stays:

   ```yaml
   args:
     - start
     - --config=/var/lib/tsune/config.yaml
     - --commands-token-file=/var/lib/tsune/state/commands.token
   ```

3. Keep `fsGroupChangePolicy: OnRootMismatch` beside `fsGroup`.
4. Run a command in the pod:

   ```sh
   kubectl exec -n tsune-system deploy/tsune-control-plane -- tsune reload --config /var/lib/tsune/config.yaml
   ```

Without that policy, Kubernetes can open the file to the group when a pod starts, and `tsune start` then does not
use it. Nobody tested these steps on a cluster yet.

To run a command on another machine, give it the address and the token. For a pod, forward the port in one terminal:

```sh
kubectl port-forward -n tsune-system deploy/tsune-control-plane 7341:7341
```

Then run the command in another terminal:

```sh
export TSUNE_URL=http://127.0.0.1:7341
export TSUNE_TOKEN="$(kubectl exec -n tsune-system deploy/tsune-control-plane -- cat /var/lib/tsune/state/commands.token)"
tsune reload
```

## Revoke a token that no file has

With PostgreSQL, a token can stay active with no file. This happens when you lose or delete the file. It also
happens when the control plane crashes, or loses the database, while it makes the token.
On a disk that does not stay, each start adds one more token, and none of them ends by itself.

1. Run `tsune token list`. The names of these tokens start with `local-commands-`.
2. For each control plane, print the start of the token in its file, and find it under `PREFIX`:

   ```sh
   head -c 8 /var/lib/tsune/state/commands.token
   ```

3. Run `tsune token revoke <name>` for each other name in that list that has no date under `REVOKED`.

If other users could read a file, revoke its token first. Then delete the file, and start the control plane again.

## Replace a lost runner token

These steps are only for a runner on the machine of the control plane, with its `runner.yaml` in the
configuration folder, which is `~/.tsune` by default.
`tsune init` ends the token `local`, so a runner that has a copy of it in another folder stops working.

1. If the file that `token_file` names is missing, run `tsune init`. For another folder than `~/.tsune`, run
   `tsune init <folder>`. It makes a new token `local`.
2. If `tsune init` stops and prints a command that makes a token, run that command.
3. Start the runner again.

On a VM and in a container, the steps are different:

- [Replace a lost runner token on a VM](vm-deployment.md#replace-a-lost-runner-token)
- [Replace a lost runner token in a container](docker.md#replace-a-lost-runner-token)

## Invite a person

Invites work when people sign in with GitHub OAuth (`auth.github.enabled`).

1. Run `tsune invite create --github <login> --role <role>`.
   The command prints the invite's link. The role is `member` when you leave it out.
2. Send the link to the person.
   Only the account that the invite is for can accept it, and only through the link.

An admin can also invite people on **Settings → Team** in the web app.

## Change a person's access

1. Run `tsune user list` to find the person's ID or login.
2. Run the command for the change:
   - To change the role, run `tsune user set-role <id-or-login> <role>`.
   - To take all access away, run `tsune user disable <id-or-login>`. This ends the person's
     active sessions.
   - To give access back, run `tsune user enable <id-or-login>`.

## Commands

```sh
tsune token list
tsune token revoke <name>
```

When using GitHub OAuth sign-in, manage team invites and users with:

```sh
tsune invite create --github <login> --role member   # admin, member, or viewer
tsune invite list
tsune invite revoke <id>

tsune user list
tsune user set-role <id-or-login> <role>
tsune user disable <id-or-login>
tsune user enable <id-or-login>
```

`tsune invite list` shows the open invites, and `tsune invite revoke <id>` cancels one.

## Token kinds

| Kind | Made with | What it can do |
| --- | --- | --- |
| Full operator | `tsune token create <name>` | Everything except take runs: the web app, the API and the CLI |
| Scoped, `run` | `--scope run` | List, inspect, run, approve, deny and cancel jobs. It cannot sign in to the web app, or manage tokens and projects |
| Scoped, `read` | `--scope read` | List and inspect jobs. It cannot sign in to the web app, or manage tokens and projects |
| Runner | `--runner` | Poll for runs and report on its own runs. It gets 403 anywhere else. `init` makes the token of the `local` runner a runner token |
| Forge access | `--forge-read owner/name --for <login>` | Read the named repositories on their forge, while its owner may read them there. It is for [an agent outside Tsune](other-agents.md), and gets 403 anywhere else |

## Roles

`--role` takes `admin`, `member` or `viewer`. A member or viewer sees only the jobs, insights and
automations of the repositories that their forge account can read. This holds whatever their role
([Access](access.md#who-reads-a-repositorys-jobs)).

## How it works

### Who owns a token

A token belongs to the person who was shown its secret. That is whoever made it or last regenerated
it in the web app, or the owner of the token that they used to do it. A token made with
`tsune token create` belongs to no one, except a forge access token, which belongs to the person in
`--for`. Nobody can regenerate a forge access token.

- Disabling the owner revokes the token.
- Changing the owner's role to one that could not hold the token also revokes it. A member or
  viewer keeps their forge access tokens, and the operator tokens that can do no more than their
  role.

### The token for the commands on this machine

With SQLite, `tsune start` makes one full operator token with the name `local-commands`. It writes the
token to `state/commands.token` beside `config.yaml`, and only your OS user can read the file.
`tsune reload`, `tsune blame` and `tsune eval` use it when you give no token. It belongs to no one, and
it works until you revoke it.

Each start checks the file:

| The file | What `tsune start` does |
| --- | --- |
| Its token works | Keeps it |
| It does not exist | Makes a new token, and the token of the lost file stops working. If you revoked the old name, or a token of another kind has it, the new token gets the next name, such as `local-commands-2` |
| Its token does not work, or is not a full operator token with no owner and no end | Prints a warning and changes nothing. Delete the file and start again |
| It is a link, or other users can read it | The same |

`tsune start` also takes away the right of other users to list or change the `state/` folder, and says so
in its log. They can still pass through it, because [step users](sandbox.md#run-steps-as-another-user) need
that.

### A token file with PostgreSQL

A control plane with PostgreSQL makes no token by itself, because it often runs in a container that starts
with an empty folder. Each start would then add one more full credential. To get a token, name a file on a
disk that stays. [Get a token file with PostgreSQL](#get-a-token-file-with-postgresql) has the steps.

`tsune start` writes a full operator token to that file, and only your OS user can read it. Whoever reads the
file is an admin of Tsune. Each control plane with a file of its own gets a token of its own, with a name such
as `local-commands-web-1` for the machine `web-1`. No start ends the token of another control plane. Two
control planes that name the same file share its token.

Each start checks the file:

| The file | What `tsune start` does |
| --- | --- |
| Its token works | Keeps it |
| It does not exist | Makes a new token. The token of a lost file stays active until you [revoke it](#revoke-a-token-that-no-file-has) |
| Its token does not work, or it is empty | Prints a warning with the way to a new token, and runs without one |
| Other users can read it | Prints a warning that names the token to revoke, and runs |
| It is a link, or Tsune did not make it | Prints a warning, changes nothing, and runs without a token |
| Tsune cannot write it | Revokes the token that it made, and stops before it listens |

The folder must exist, except `state/` beside `config.yaml`, which Tsune makes. It must be on a file system that
supports locks. If other users can write to the folder, they can replace the file, and `tsune start` warns about it.

With SQLite, `tsune start` refuses the flag, because the token is always in `state/commands.token`.
[SECURITY.md](../SECURITY.md#the-token-for-the-commands) says who can read the file.

### Who an automation acts for

An automation saved in the web app or the API acts for the person who saved it. When they saved it
with a token, it acts for the owner of that token. **Automations** shows who that is. Its schedule
starts jobs only while that person can start jobs.

- Disabling the person, or making them a viewer, pauses the automation.
- Enabling them, or giving back a role that starts jobs, resumes it.
- Anyone who can start jobs can still run a paused automation by hand.
- An automation saved with a token that belongs to no one never pauses. Neither does one in
  `factory/automations/`.

### How an invite names its person

An invite for a GitHub login is for the account that has that login when the invite is made.
`tsune invite create` and **Settings → Team** look up the account's numeric user ID on GitHub.
Only that account can accept the invite, even if it later changes its login.

### Forge accounts

Tsune keeps each person's forge accounts by the forge's numeric ID for them:

- Their GitHub account comes from signing in, which keeps its login up to date.
- Their account on each Forgejo in `forges` is linked by an admin in **Settings → Team**
  ([Forgejo](forgejo.md#6-link-your-teams-forgejo-accounts)).

### Who started the job

Tsune's own account opens every pull request, so the pull request and its commits name the person
who started the job:

- **Body:** It ends with `Started by @ana from the web app · Job j_123`. When `server.public_url` is
  set, `j_123` links to the job. When Tsune cannot name the person, the line is only `Job j_123`.
- **Assignee:** The pull request is assigned to them when it opens. If the forge cannot assign them,
  the pull request opens all the same and the step's log says why. Tsune never asks them for a
  review.
- **Commits:** `tsune push` adds `Co-authored-by: ana <5+ana@users.noreply.github.com>` to the
  job's commits that are not on `origin` yet, so those commits get new IDs.

`tsune push` never uses the person's own email address. It never changes a commit that was pushed
already, a merge, or a commit that someone else made. When a commit that it would change is signed,
it leaves all the commits as they are. The same limits apply when it
[rebases the job's commits](push-guard.md#pushes-and-failed-steps).

The name comes from the GitHub account that the person signs in with, or the
[Forgejo account that they linked](forgejo.md#6-link-your-teams-forgejo-accounts). Tsune follows it
by its ID, so a rename is followed.

When the person has no linked account on the repository's forge, nothing names them. For an
automation, it is the person who saved it. For a linked job, it is the person that its parent acts
for. Someone who replies to a job or runs it again does not take their place. A job started with a
token made on the host, and an eval job, name nobody. The pull request of an eval job does not name
the job either.
