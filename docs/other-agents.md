# GitHub access for other agents

A host that runs Jidoka often runs other coding agents too, such as Claude Code sessions in a
terminal. Jidoka can give such an agent tokens of its [GitHub App](github-app.md), so that `git` and
`gh` can read your repositories. Each token reads one repository and lasts an hour. The agent never
gets the key of the app.

The tokens cannot push, comment or merge. For an agent that must write, create a second GitHub App
with its own identity.

## Set it up

**Warning:** Give the agent an OS user of its own, which cannot read or write Jidoka's files. An agent
that runs as the user of the control plane can get around every limit on this page.

You need a control plane with a [GitHub App](github-app.md), and the `jidoka` binary in the `PATH` of
the agent. You also need a git that knows when a password expires, from version 2.40. We tested this
setup with git 2.54.

### 1. Make a token for the agent

1. As the user of the control plane, make a forge access token. Repeat `--forge-read` for each
   repository:

   ```sh
   jidoka token create helper --forge-read owner/name --forge-read owner/other
   ```

   Each repository must be a project in Jidoka. The command prints the token once.
2. As the user of the agent, save the token in a file that only this user can read:

   ```sh
   mkdir -p ~/.config/jidoka
   (umask 077 && cat > ~/.config/jidoka/agent.token)
   ```

   Paste the token, press Enter, then press Ctrl+D.

### 2. Set up git

1. Add this to `~/.gitconfig` of the agent's user:

   ```ini
   [credential "https://github.com"]
   	helper =
   	helper = cache --timeout=3600
   	helper = !jidoka github credential --token-file ~/.config/jidoka/agent.token
   	useHttpPath = true
   ```

   The empty `helper =` line removes the helpers from other files. Without it, a keychain helper can
   save the token on the disk.
2. If the control plane does not listen on `http://127.0.0.1:7331`, add `--url` with its address to
   the last helper.
3. Read a private repository to check the setup:

   ```sh
   git ls-remote https://github.com/owner/name.git
   ```

If your clones use SSH addresses, add this too:

```ini
[url "https://github.com/"]
	insteadOf = git@github.com:
```

### 3. Set up gh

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
3. In a clone, run `gh pr list` to check it.

The script works only in a clone, because it reads the repository from `origin`.

## Take the access away

1. Run `jidoka token revoke helper`. The agent can get no more tokens.
2. To end the tokens in git's cache at once, run `git credential-cache exit` as the user of the agent.

A token that the agent copied works until it expires, at most an hour later.

## Commands

| Command | What it does |
| --- | --- |
| `jidoka token create <name> --forge-read owner/name` | Make a forge access token |
| `jidoka github token --repo owner/name` | Print a GitHub token that reads the repository. It uses no cache |
| `jidoka github credential` | Answer git as a credential helper |

| Setting of `jidoka github` | Default |
| --- | --- |
| `--token-file`, the file that holds the forge access token | The value of `JIDOKA_TOKEN` |
| `--url`, the address of the control plane | `JIDOKA_URL`, or `http://127.0.0.1:7331` |

These commands never read `config.yaml`, because git runs a helper in the folder of the repository.
A repository could hold a file that sends the token to another address.

## When it fails

| Message | Fix |
| --- | --- |
| `could not reach control plane` | Start the control plane, then run the command again |
| `token "helper" cannot read owner/name` | Make a new token that names the repository too |
| `owner/name is not a project in Jidoka` | Add the project in **Settings → Projects** |
| `the GitHub App is not installed on owner/name` | [Install the app](github-app.md#3-install-it-on-your-repositories) on the repository |
| `a token that only reads owner/name needs a GitHub App` | Set up a [GitHub App](github-app.md). Forgejo cannot make such a token |

## How it works

- **The token.** It has the permissions of an [agent's token](credentials.md#which-token-an-agent-gets)
  in a run. It can read code, pull requests, issues, checks, statuses and actions.
- **The cache.** `git credential-cache` keeps each token in memory, and asks for a new one five
  minutes before it expires.
- **A stopped control plane.** Tokens in the cache still work. Git fails at once for any other
  repository, and does not ask for a password. After a restart, the next command works.
- **The audit log.** Each request adds `forge.token.created`, with the name of the forge access token
  and the repository. The log never holds the GitHub token.

[ADR 0031](adr/0031-the-control-plane-gives-forge-tokens-to-other-agents.md) says why the control
plane makes the tokens.

## Limits

- **The same OS user.** An agent that runs as the user of the control plane can open Jidoka's
  database and make any token. It can also change `private_key_command` in `config.yaml` and reload.
- **A copied token.** The agent holds the token itself. A prompt injection can send the token
  elsewhere, where it works until it expires.
- **The cache.** Every process of the agent's user can ask git for the token.
- **The rate limit.** The agent uses the app, so its requests can count against the same limit as
  Jidoka's.
