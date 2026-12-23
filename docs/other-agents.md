# Repository access for other agents

A host that runs Jidoka often runs other coding agents too, such as Claude Code sessions in a
terminal. Jidoka can let such an agent read your repositories on GitHub and Forgejo. The agent never
gets the key of the GitHub App or the token of the Forgejo bot.

Each agent has a forge access token, and each such token belongs to a team member. The agent reads
only the repositories that the token names, and only while that person may read them on the forge.
The agent cannot push, comment or merge.

## Set it up

**Warning:** Give the agent an OS user of its own, which cannot read or write Jidoka's files. An agent
that runs as the user of the control plane can get around every limit on this page.

You need these things:

- a control plane with a [GitHub App](github-app.md), a [Forgejo server](forgejo.md) or both
- the `jidoka` binary in the `PATH` of the agent
- git 2.40 or newer. We tested this setup with git 2.54

### 1. Make a token for the agent

1. Make sure that the owner is [on the team](people.md). For Forgejo,
   [link their account](forgejo.md#6-link-your-teams-forgejo-accounts) too.
2. As the user of the control plane, make the token. Name the owner by GitHub login, and repeat
   `--forge-read` for each repository:

   ```sh
   jidoka token create helper --for octocat --forge-read owner/name --forge-read git.example.com/team/app
   ```

   Each repository must be a project in Jidoka. The command prints the token once.
3. As the user of the agent, save the token in a file that only this user can read:

   ```sh
   mkdir -p ~/.config/jidoka
   (umask 077 && cat > ~/.config/jidoka/agent.token)
   ```

   Paste the token, press Enter, then press Ctrl+D.

### 2. Set up git for GitHub

1. Add this to `~/.gitconfig` of the agent's user:

   ```ini
   [credential "https://github.com"]
   	helper =
   	helper = cache --timeout=3600
   	helper = !jidoka forge credential --token-file ~/.config/jidoka/agent.token
   	useHttpPath = true
   [url "https://github.com/"]
   	insteadOf = git@github.com:
   ```

   The empty `helper =` line removes the helpers from other files. Without it, a keychain helper can
   save the token on the disk.
2. If the control plane does not listen on `http://127.0.0.1:7331`, add `--url` with its address to
   the last helper.
3. Read a private repository to check the setup:

   ```sh
   git ls-remote https://github.com/owner/name.git
   ```

### 3. Set up git for Forgejo

Git reads Forgejo through the control plane, at `/forge/<host>/`.

1. Add this to the same file, with the address of your control plane and the host of your server:

   ```ini
   [credential "http://127.0.0.1:7331"]
   	helper =
   	helper = !jidoka forge credential --token-file ~/.config/jidoka/agent.token
   [url "http://127.0.0.1:7331/forge/git.example.com/"]
   	insteadOf = https://git.example.com/
   	insteadOf = git@git.example.com:
   ```

2. Read a private repository to check the setup:

   ```sh
   git ls-remote https://git.example.com/team/app.git
   ```

**Caution:** Use an HTTPS address when the agent runs on another machine than the control plane. The
agent sends its token with each request.

### 4. Set up gh

`gh` has no setting for a command that supplies a token. A small script gets the token from git, so
both use the same cache.

1. Save this as `gh` in a folder that comes before the real `gh` in the `PATH` of the agent. Set the
   path in the last line to the real `gh`:

   ```sh
   #!/bin/sh
   set -eu
   url=$(git remote get-url origin)
   answer=$(printf 'url=%s\n\n' "$url" | git credential fill)
   printf '%s\n' "$answer" | git credential approve
   GH_TOKEN=$(printf '%s\n' "$answer" | sed -n 's/^password=//p')
   export GH_TOKEN
   exec /usr/bin/gh "$@"
   ```

2. Make the script executable with `chmod +x`.
3. In a clone from GitHub, run `gh pr list` to check it.

The script works only in a clone, because it reads the repository from `origin`.

### 5. Read pull requests and issues on Forgejo

The control plane passes on reads of Forgejo's API too, below
`/forge/<host>/api/v1/repos/<owner>/<name>`. In bash, this keeps the token out of the list of
processes:

```bash
curl -H @<(printf 'Authorization: Bearer %s' "$(cat ~/.config/jidoka/agent.token)") \
  http://127.0.0.1:7331/forge/git.example.com/api/v1/repos/team/app/pulls
```

## Take the access away

1. Run `jidoka token revoke helper`, or revoke the token in **Settings → Tokens**. The agent can read
   nothing more on Forgejo, and gets no more GitHub tokens.
2. To end the GitHub tokens in git's cache at once, run `git credential-cache exit` as the user of the
   agent.

A GitHub token that the agent copied works until it expires, at most an hour later.

Access also ends without you. Disabling the owner in Jidoka revokes the token. When the owner loses
access on the forge, Jidoka stops within five minutes.

## Reference

### Commands

| Command | What it does |
| --- | --- |
| `jidoka token create <name> --forge-read <repository> --for <login>` | Make a forge access token |
| `jidoka forge token --repo owner/name` | Print a GitHub token that reads the repository. It uses no cache |
| `jidoka forge credential` | Answer git as a credential helper |

| Setting of `jidoka forge` | Default |
| --- | --- |
| `--token-file`, the file that holds the forge access token | The value of `JIDOKA_TOKEN` |
| `--url`, the address of the control plane | `JIDOKA_URL`, or `http://127.0.0.1:7331` |

These commands never read `config.yaml`, because git runs a helper in the folder of the repository.
A repository could hold a file that sends the token to another address.

### What an agent can read

| Forge | How | What |
| --- | --- | --- |
| GitHub, with a GitHub App | A token for one repository, for an hour | What an [agent of a run](credentials.md#which-token-an-agent-gets) can read: code, pull requests, issues, checks, statuses and actions |
| GitHub, without an app | Not possible | Nothing. Jidoka has no token that it can narrow |
| Forgejo 11 or newer | Through the control plane | Code, branches, tags, commits and their statuses, issues, pull requests, reviews, labels and milestones |

On Forgejo, Jidoka refuses everything else. That includes Git LFS files, Actions logs, releases, and
the timeline of an issue, which can name other repositories.

### When it fails

| Message | Fix |
| --- | --- |
| `could not reach control plane` | Start the control plane, then run the command again |
| `token "helper" cannot read owner/name` | Make a new token that names the repository too |
| `owner/name is not a project in Jidoka` | Add the project in **Settings → Projects** |
| `octocat may not read all of its code, issues and pull requests` | Give the owner read access on the forge, or make a token for another owner |
| `octocat has no linked account on git.example.com` | [Link the account](forgejo.md#6-link-your-teams-forgejo-accounts) |
| `cannot tell who may read the code` | Add the bot to the team that the message names |
| `the GitHub App is not installed on owner/name` | [Install the app](github-app.md#3-install-it-on-your-repositories) on the repository |
| `a token that only reads owner/name needs a GitHub App` | Set up a [GitHub App](github-app.md) |

## How it works

- **Who may read.** Jidoka asks the forge about the owner's linked account. It asks about admins of
  Jidoka too. When the forge gives no answer, Jidoka refuses.
- **Part of a repository.** A Forgejo team can give its members the issues without the code. Such a
  member cannot own an agent that reads the repository.
- **A stopped control plane.** GitHub tokens in git's cache still work. Git fails at once for
  everything else, and does not ask for a password. After a restart, the next command works.
- **The audit log.** It has `forge.token.created` for each GitHub token and `forge.read` for each read
  of Forgejo, with the name of the forge access token and the repository. It has each refusal too. It
  never holds a token.

[ADR 0031](adr/0031-other-agents-read-as-their-owner-through-the-control-plane.md) gives the reasons.

## Limits

- **The same OS user.** An agent that runs as the user of the control plane can open Jidoka's
  database and make any token. It can also change `private_key_command` in `config.yaml` and reload.
- **A copied token.** Whoever has the forge access token reads as its owner until you revoke it. A
  prompt injection can send a token elsewhere.
- **Linked Forgejo accounts.** An admin of Jidoka links them, and Forgejo does not confirm the link.
  An admin who can also make tokens on the host could link an account that is not theirs.
- **The cache.** Every process of the agent's user can ask git for a token.
- **The rate limit.** The agent uses Jidoka's account on the forge, so its requests can count against
  the same limit.
