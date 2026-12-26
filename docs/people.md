# People and tokens

People reach Jidoka with a token, or by signing in with GitHub. Programs and runners reach it with a
token. Use the `jidoka token`, `jidoka invite` and `jidoka user` commands to give each person and
program the access that it needs, and to take it away.

These commands open the database directly, SQLite or `DATABASE_URL`, so they work before the server
starts.

## Make a token

1. Choose the kind of token from the [token kinds](#token-kinds).
2. Run the command for that kind:

   ```sh
   jidoka token create <name>                # full operator token: web app, API and CLI
   jidoka token create <name> --scope run    # scoped bot token: list, inspect, run, approve, deny and cancel jobs
   jidoka token create <name> --scope read   # read-only bot token: list and inspect jobs
   jidoka token create <name> --runner       # runner token: take runs and report on them
   jidoka token create <name> --forge-read owner/name --for <login>   # forge access token: read as that person
   ```

   The command prints the token's secret.

## Revoke a token

1. Run `jidoka token list` to find the token's name.
2. Run `jidoka token revoke <name>`.
   Revoking a token ends its active sessions.

## Invite a person

Invites work when people sign in with GitHub OAuth (`auth.github.enabled`).

1. Run `jidoka invite create --github <login> --role <role>`.
   The command prints the invite's link. The role is `member` when you leave it out.
2. Send the link to the person.
   Only the account that the invite is for can accept it, and only through the link.

An admin can also invite people on **Settings → Team** in the web app.

## Change a person's access

1. Run `jidoka user list` to find the person's ID or login.
2. Run the command for the change:
   - To change the role, run `jidoka user set-role <id-or-login> <role>`.
   - To take all access away, run `jidoka user disable <id-or-login>`. This ends the person's
     active sessions.
   - To give access back, run `jidoka user enable <id-or-login>`.

## Commands

```sh
jidoka token list
jidoka token revoke <name>
```

When using GitHub OAuth sign-in, manage team invites and users with:

```sh
jidoka invite create --github <login> --role member   # admin, member, or viewer
jidoka invite list
jidoka invite revoke <id>

jidoka user list
jidoka user set-role <id-or-login> <role>
jidoka user disable <id-or-login>
jidoka user enable <id-or-login>
```

`jidoka invite list` shows the open invites, and `jidoka invite revoke <id>` cancels one.

## Token kinds

| Kind | Made with | What it can do |
| --- | --- | --- |
| Full operator | `jidoka token create <name>` | Everything except take runs: the web app, the API and the CLI |
| Scoped, `run` | `--scope run` | List, inspect, run, approve, deny and cancel jobs. It cannot sign in to the web app, or manage tokens and projects |
| Scoped, `read` | `--scope read` | List and inspect jobs. It cannot sign in to the web app, or manage tokens and projects |
| Runner | `--runner` | Poll for runs and report on its own runs. It gets 403 anywhere else. `init` makes the token of the `local` runner a runner token |
| Forge access | `--forge-read owner/name --for <login>` | Read the named repositories on their forge, while its owner may read them there. It is for [an agent outside Jidoka](other-agents.md), and gets 403 anywhere else |
| `any` | made before tokens had roles | Both operator and runner work. `jidoka token list` shows it as `any`. Replace it with one token of each kind |

## Roles

`--role` takes `admin`, `member` or `viewer`. A member or viewer sees only the jobs, insights and
automations of the repositories that their forge account can read. This holds whatever their role
([Access](access.md#who-reads-a-repositorys-jobs)).

## How it works

### Who owns a token

A token belongs to the person who was shown its secret. That is whoever made it or last regenerated
it in the web app, or the owner of the token that they used to do it. A token made with
`jidoka token create` belongs to no one, except a forge access token, which belongs to the person in
`--for`. Nobody can regenerate a forge access token.

- Disabling the owner revokes the token.
- Changing the owner's role to one that could not hold the token also revokes it. A member or
  viewer keeps their forge access tokens, and the operator tokens that can do no more than their
  role.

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
`jidoka invite create` and **Settings → Team** look up the account's numeric user ID on GitHub.
Only that account can accept the invite, even if it later changes its login.

### Forge accounts

Jidoka keeps each person's forge accounts by the forge's numeric ID for them:

- Their GitHub account comes from signing in, which keeps its login up to date.
- Their account on each Forgejo in `forges` is linked by an admin in **Settings → Team**
  ([Forgejo](forgejo.md#6-link-your-teams-forgejo-accounts)).

### Who started the job

Jidoka's own account opens every pull request, so the pull request and its commits name the person
who started the job:

- **Body:** It ends with `Started by @ana from the web app · Job j_123`. When `server.public_url` is
  set, `j_123` links to the job. When Jidoka cannot name the person, the line is only `Job j_123`.
- **Assignee:** The pull request is assigned to them when it opens. If the forge cannot assign them,
  the pull request opens all the same and the step's log says why. Jidoka never asks them for a
  review.
- **Commits:** `jidoka push` adds `Co-authored-by: ana <5+ana@users.noreply.github.com>` to the
  job's commits that are not on `origin` yet, so those commits get new IDs.

`jidoka push` never uses the person's own email address. It never changes a commit that was pushed
already, a merge, or a commit that someone else made. When a commit that it would change is signed,
it leaves all the commits as they are. The same limits apply when it
[rebases the job's commits](push-guard.md#pushes-and-failed-steps).

The name comes from the GitHub account that the person signs in with, or the
[Forgejo account that they linked](forgejo.md#6-link-your-teams-forgejo-accounts). Jidoka follows it
by its ID, so a rename is followed.

When the person has no linked account on the repository's forge, nothing names them. For an
automation, it is the person who saved it. For a linked job, it is the person that its parent acts
for. Someone who replies to a job or runs it again does not take their place. A job started with a
token made on the host, and an eval job, name nobody. The pull request of an eval job does not name
the job either.
