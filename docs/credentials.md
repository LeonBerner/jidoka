# Credentials

A credential is an environment variable that a tool already reads, such as `ANTHROPIC_API_KEY`.
Credentials live on runners, and the control plane never holds a credential that a step uses.
`runner.yaml` gives a credential to steps in one of two ways:

- **`credentials`** keeps the value with the runner, and steps hold a placeholder. Use it for a key
  that a tool sends over HTTPS to hosts that you can name. Local, Docker and Kubernetes runners
  have it.
- **`env`** passes the variable through unchanged, and every step can read it. Use it for
  everything else. That includes settings, a key that a tool signs requests with, such as AWS
  credentials, and the path of a service account file.

Every step of every pipeline on a runner gets that runner's credentials. Run pipelines that need
different credentials on different runners. On a Kubernetes runner, `credentials` and `env` both
name keys of one Secret, as [What steps can use](runners.md#add-a-kubernetes-runner) describes.

## Keep keys out of steps

1. In `runner.yaml`, add an entry under `credentials` for each key, with the hosts that can
   receive it:

   ```yaml
   credentials:
     - name: ANTHROPIC_API_KEY
       hosts: [api.anthropic.com]
     - name: OPENAI_API_KEY
       hosts: [api.openai.com, chatgpt.com]
       file: /etc/tsune/openai.key
   ```

2. Give the runner each value. Export the variable for the runner, or write the value to the file
   that `file` names.
3. If a setting such as `ANTHROPIC_BASE_URL` sends a tool to a gateway, put the gateway's host in
   `hosts`. It replaces the vendor's host. Pass the setting itself in `env`.
4. Restart the runner. A runner whose variable is not set, or whose file it cannot read, does not
   start.

[Credential settings](#credential-settings) describes each key.

## Create the Claude token

Only a sandboxed login run needs this token. Without the sandbox, Claude Code uses your own login.
The token needs a Pro, Max, Ultra, Team or Enterprise plan.

1. On the machine that has your Claude subscription, run `claude setup-token`.
2. Sign in in the browser, and copy the token that the command prints. Claude Code does not save
   it anywhere.
3. Export the token for the runner:

   ```sh
   export CLAUDE_CODE_OAUTH_TOKEN=<the token>
   ```

4. Name it in `credentials` in `runner.yaml`:

   ```yaml
   credentials:
     - name: CLAUDE_CODE_OAUTH_TOKEN
       hosts: [api.anthropic.com]
   login: true
   sandbox:
     enabled: true
   ```

5. Create a new token before the year ends. The token lasts one year.

Claude Code sends the token as `Authorization: Bearer` from a private `HOME`.

## Copy more login files

With the sandbox, `login.copy` lists more paths below your home, as a block in place of `true`.

`settings.json` and `~/.claude.json` hold hooks and MCP servers that run as the step. Copy them
only when you wrote every line in them.

1. In `runner.yaml`, list the paths under `login.copy`:

   ```yaml
   login:
     copy: [.claude/skills, .claude/CLAUDE.md]
   sandbox:
     enabled: true
   ```

2. Restart the runner.

## Credential settings

| Key | Meaning |
| --- | --- |
| `name` | The variable that a step sees, with a placeholder in it. It cannot be in `env` too |
| `hosts` | The HTTPS hosts that can receive the value, each with an optional port. No wildcards |
| `file` | A file that holds the value, which is one line. The runner reads it at each use, so a new key applies to the next request. Without `file`, the value is the runner's own variable `name`. A Kubernetes runner has no `file`: the value is the Secret's key `name` |
| `login` | `true` lets a local runner's steps use the logins made on that machine. See [Login mode](#login-mode) |
| `login.copy` | With the sandbox, the paths below your home that the runner copies into the run's private home. The default is an empty list. Without the sandbox, `runner.yaml` is rejected when it sets `login.copy` |

A path in `login.copy` is a file or a directory. If a path does not exist, or has a symbolic link
anywhere in it, the run fails before its first step and names the path. A skill linked to another
folder is such a link. One run copies at most 64 MiB. The runner copies nothing else.

## Which credential to use

| Credential | Team runner | Own machine, own work | Notes |
| --- | --- | --- | --- |
| Anthropic API key, `ANTHROPIC_API_KEY` | Yes | Yes | Billed to the key owner |
| Bedrock, Google Cloud or Foundry variables | Yes | Yes | Billed through the provider |
| OpenAI API key, `OPENAI_API_KEY` | Yes | Yes | `codex exec` ignores it, so the runner pipes it to `codex login --with-api-key` in the run's private home before the first step |
| Claude login, `login: true` | No | Yes | Local runners without the sandbox only: the step uses your real home and keychain. With the sandbox, use the token below |
| Claude `setup-token`, `CLAUDE_CODE_OAUTH_TOKEN` | No | Yes | Lasts one year, so a run never refreshes it. Local or Kubernetes. Needed for Claude Code in a sandboxed login run |
| ChatGPT login, `login: true` | No | Yes | Local runners only, with `slots: 1`. With the sandbox, a refresh in a run can break your own login. See [When a login refreshes inside a run](#when-a-login-refreshes-inside-a-run) |
| Pi login, `login: true` | No | Yes | Local runners only. With the sandbox, it has the same risk as the ChatGPT login |

This table is a reading of the vendor pages below, not legal advice. Check your own agreement with
each provider.

- **Anthropic** says that OAuth is for ordinary use by subscription purchasers. Its advertised plan
  limits assume individual use. API keys are for products and for customers' authorized users. See
  [Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance).
- **OpenAI** calls API keys the right way to authenticate automation. A ChatGPT login in CI needs
  a trusted private runner, one machine or one job stream at a time, and no public repositories.
  See [CI/CD authentication](https://learn.chatgpt.com/docs/auth/ci-cd-auth) and
  [access tokens](https://learn.chatgpt.com/docs/enterprise/access-tokens).

## Which tools work behind the proxy

Each tool ran with only a placeholder behind a test proxy that answered as the vendor's API. The
table therefore shows what each tool sends and accepts. Nobody made a run with a real key for
this page.

| Tool | Versions | Works | Header with the key |
| --- | --- | --- | --- |
| Claude Code | 2.1.339, 2.1.345 | Yes, with `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` | `x-api-key` or `Authorization: Bearer` |
| Codex | 0.174.0 | Yes. It sends its key to `chatgpt.com` as well as to `api.openai.com` | `Authorization: Bearer` |
| Pi | 1.10.0 | Yes | As the provider's |
| Antigravity (`agy`) | 1.5.32 | Yes, with `"modelProvider": "gemini"` in `.gemini/antigravity-cli/settings.json`. Bind `GEMINI_API_KEY` to `generativelanguage.googleapis.com` | `x-goog-api-key` |
| `git` | 2.39.5, 2.54.0 | Yes | `Authorization: Basic` |
| `gh` | 2.102.0, 2.107.0 | Yes | `Authorization: token` |

All of them ran on Linux in the runner image. Claude Code, `git` and `gh` ran on macOS too.

## The login of the GitHub CLI

Without `GH_TOKEN`, `GITHUB_TOKEN` and `github.app`, `tsune start` asks one question in the terminal: can it
use the login of the GitHub CLI (`gh`)? It calls `gh` only after a yes. Enter alone is a no. What you typed
before the question is no answer.

**Warning:** With the login, the control plane reads, comments, changes issues and pull requests, and merges on
GitHub as you. The login can often do more, such as write to each repository that you can write to. To limit
this, export a fine-grained token as `GH_TOKEN`, or set up a [GitHub App](github-app.md).

Tsune keeps the answer in `state/gh-login`, for that folder only. To change it, or to answer without a
terminal, start with `--gh-login=yes` or `--gh-login=no`. The answer does not count when another user owns the file
or its folder, or can write to one of them. Then `tsune start` says so and asks again.

Tsune reads the login once, with `gh auth token`, and keeps it in memory. After you sign in to `gh` again or
sign out, start Tsune again. A `GH_TOKEN` in the environment wins over the login.

Only the control plane uses the login. Agents do not get it. `tsune runner start` and `tsune runner check` never
use it, so give a runner its own token. For the same login, start it like this:

```sh
GH_TOKEN=$(gh auth token) tsune runner start
```

**Warning:** The steps of this runner can then use the login too.

## GitHub token scopes

With a [GitHub App](github-app.md), each run gets its own token for its repository, which lasts an
hour. The token scopes below then do not apply.

Without an app, steps use the runner's `GH_TOKEN`, so `gh` and `git` can clone, push and open pull
requests. On a local, Docker or Kubernetes runner, steps hold a placeholder for it. Use a token
limited to the repositories that the bot works on.

`tsune runner check` and `tsune runner start` check a classic token's scopes and print a warning
in these cases:

| The classic token | The warning |
| --- | --- |
| Reports scopes beyond `repo` (private repositories), `public_repo` (public repositories) and `workflow` (changes to `.github/workflows/`) | Names the extra scopes, such as `delete_repo` or `admin:public_key`. Any step can use these permissions too |
| Lacks `workflow` | GitHub refuses a push that changes `.github/workflows/` without it. Add the scope with `gh auth refresh -s workflow` |

Each warning prints once. The commands never print the token value, and a warning does not stop
the runner. If GitHub cannot report scopes, the runner continues without a scope warning.

Fine-grained tokens do not report OAuth scopes, so they produce no scope warning. A missing warning
is not a check of their repository permissions. Kubernetes runners use the token in their Secret,
which only the egress proxy holds, so this local check does not apply to them.

## Which token an agent gets

Each run has two tokens for its repository, and an agent gets the one that only reads.

| Step | The token |
| --- | --- |
| A `run:` step, such as `publish.sh` | The run's token, which writes. `tsune push` and `tsune pr open` use it |
| An `agent:` step | The token that only reads, in place of the run's |
| An agent that a script starts with `tsune agent` or `tsune agent-log` | The token that only reads. The script keeps the run's |
| An eval job's `agent:` step, and the merge gate's agent | None |

| Forge | The token that only reads |
| --- | --- |
| GitHub, with a [GitHub App](github-app.md) | One made for the run, with `contents`, `pull_requests`, `issues`, `checks`, `statuses` and `actions` at `read`. It lasts an hour, and Tsune refreshes it as it refreshes the run's |
| GitHub, without an app | The runner's `TSUNE_READ_TOKEN`, a token that you make that only reads the repositories that the bot works on. Tsune cannot narrow a `GH_TOKEN`. Without `TSUNE_READ_TOKEN`, agents keep `GH_TOKEN` and the runner warns when it starts. A Kubernetes runner has no such setting |
| [Forgejo](forgejo.md) | None: Forgejo cannot narrow the bot's token, so agents keep it |

Steps get the token that only reads as `TSUNE_FORGE_AGENT_TOKEN`. It is a placeholder on a local,
Docker or Kubernetes runner. `tsune agent` puts it in `TSUNE_FORGE_TOKEN`, `GH_TOKEN` and
`GITHUB_TOKEN` before it starts the agent.

## The home repository's token

A run whose project has a [home repository](home-repository.md) holds a second token, to clone the
home repository with. `git` gets each token only for its own repository.

| Forge | The token | Can it write? |
| --- | --- | --- |
| GitHub, with a [GitHub App](github-app.md) | One made for the run, with `contents: read` on the home repository alone. It lasts an hour | No |
| GitHub, without an app | The runner's `GH_TOKEN`, which must reach the home repository | Where that token can. Tsune cannot narrow it |
| [Forgejo](forgejo.md) | The bot's own token | Where the bot can. If no job works in the home repository, give the bot read access only |

Local, Docker and Kubernetes runners keep both tokens from steps, with a placeholder for each.

A run of a job in a home repository can read
[the projects that name it](home-repository.md#the-projects-of-a-home-repository), and the same
table holds for them. With a GitHub App, Tsune makes one token for all the projects of one owner.
It has `contents: read` on those repositories and nothing else. `git` still gets it only for those
repositories.

A [linked job of work planned in a home repository](home-repository.md#the-other-linked-jobs-of-the-same-work)
gets the same tokens for the home's other projects. It reads the open branches of the work's other
linked jobs with them, and can push to none of them. An ordinary job in a project, a merge gate
run and an eval job get no token for any project.

## How it works

### How the runner fills in a credential

The runner serves a proxy to its steps, and sets the variables that tools find it by. The proxy
ends TLS for the hosts that a credential is bound to. It uses a certificate authority of its own
that only steps trust. It puts the value in place of the placeholder and sends the request on. It
tunnels every other connection without reading it. The forge token works the same way on its own,
bound to the forge's hosts, so it needs no entry.

- With the sandbox on, the proxy [refuses a private address](sandbox.md#what-the-proxy-opens) that
  neither a credential nor `sandbox.reach` names. A step can still connect without the proxy.
- A request that carries a placeholder to a bound host of another credential gets a 403. The
  runner's log names the host.
- The value goes into headers, a Basic password, and query parameters whose name ends in `key` or
  `token`. It never goes into a body, a path or another parameter, which a host could publish.

On a Kubernetes runner, the cluster's egress proxy does this instead. It holds the keys of the
Secret. The runner registers each run with it before the run's Job starts. It registers a
password, the run's forge token, and a placeholder of the run's own for each token and key. A Kubernetes run's
placeholders therefore work for that run alone, as a local or Docker run's do.

### Why an agent gets the token that only reads

A step that pushes or opens a pull request needs a token that writes, and an agent does not. An
agent reads issues, pull requests, checks and the repository, and Tsune's own commands do the
writing. With the token that only reads, the forge refuses a push, a comment or a merge, whatever
command the agent makes it with. `git fetch`, `gh pr view`, `gh pr diff`, `gh pr checks`,
`gh run view --log-failed` and `gh issue view` keep working. An agent that cannot push also cannot
open the pull request, so the shipped `publish.sh` opens it from what `agents/publish.md` writes.

### Login mode

`login: true` in `runner.yaml` lets a local runner's steps use the logins made on that machine.
What a step gets depends on the [sandbox](sandbox.md).

- **Without the sandbox**, a step runs as the OS user and can already read and write the whole
  home. It gets the real `HOME`, `USER` and `LOGNAME`, so git, `gh`, `ssh` and Claude Code's
  keychain login work as they do in your terminal. Nothing is copied, and `login.copy` is an error.
- **With `sandbox.enabled: true`**, the sandbox hides your real home. Steps get a private `HOME`,
  as in every other mode, and the runner seeds it. Before the first step, the runner copies the
  files in the table into it, outside the sandbox. A step that edits a copy changes only its own
  run.

The runner copies contents only. It refuses a source that is a symbolic link or not a regular
file. A link in your home therefore never leads a copy somewhere else. It never copies anything back to
your home.

| Harness | Copied from your home | Otherwise | Source |
| --- | --- | --- | --- |
| Claude Code | Nothing. Its login is in the macOS keychain, which a private `HOME` cannot reach | `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in `credentials` | [Claude Code authentication](https://code.claude.com/docs/en/authentication) |
| Codex | `.codex/auth.json` | `OPENAI_API_KEY` in `credentials` | [Codex authentication](https://learn.chatgpt.com/docs/auth) and `AuthCredentialsStoreMode` in `codex-rs/config/src/types.rs` |
| Pi | `.pi/agent/auth.json` | The provider's API key variable in `credentials` | [Pi configuration](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/docs/configuration.md) |
| Antigravity (`agy`) | Nothing. Its login is in the keychain | `GEMINI_API_KEY` in `credentials`, with `.gemini/antigravity-cli/settings.json` in `login.copy` | [agy installation and auth](https://antigravity.google/docs/install.md) |

Codex keeps its login in `auth.json` only when `cli_auth_credentials_store` is `file`, which is its
default. If you set it to `keyring` or `auto`, the login may be in the keychain, and the runner
copies nothing. The runner skips a login file that is missing.

With `OPENAI_API_KEY` in `credentials` as well, a login with the key replaces the run's copy of
`auth.json`, because `codex exec` reads no key from its environment. A login run without the
sandbox uses your own home. The runner then logs nothing in there, and Codex uses your own login.

The `agy` row comes from its documentation, because no login run here used `agy`.

## Limits

### What the proxy does not stop

- **A step can use a credential during its run.** It can spend on the key or call the forge. Set
  spend limits, and limit what the token allows.
- **A step that can read the runner can read the credentials.** That is a local runner with neither
  the [sandbox](sandbox.md) nor [`step_users`](sandbox.md#run-steps-as-another-user). On macOS,
  prefer `file` to an exported variable, because a step can read the environment of the program
  that started the runner. See [The local sandbox](runner-security.md#the-local-sandbox).
- **A login is not a credential.** [Login mode](#login-mode) gives steps the login itself.

### Tools that need the key in `env`

Two kinds of tool do not work with a placeholder, so their key must go in `env`:

- a tool that checks the key's format before it sends it, or that signs requests with the key
- a tool that ignores `HTTPS_PROXY`, or that does not trust the certificates in `SSL_CERT_FILE`,
  `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE` or `GIT_SSL_CAINFO`. On macOS that includes a Go
  program built with a Go older than 1.27.

### What the token that only reads does not stop

The token that only reads stops an agent's own push. It does not stop all pushes:

- **A script holds the token that writes while its agent runs.** An agent may be able to read the
  token from that process, such as from `/proc` on Linux or with `ps` on macOS.
- **A later step runs what an agent left.** An agent can change a script, a build file or a check
  in the workspace that a later step runs with the token that writes. `tsune push` itself runs no
  hook, filter, fsmonitor or other program that the repository's `.git` names.
- **A local runner without the sandbox** gives steps the user's own `gh` login and SSH keys.

The [push guard and the tripwire](push-guard.md) and the forge's branch rules stay the
backstop.

### When a login refreshes inside a run

This applies to a sandboxed login run. Without the sandbox, a step edits your real login files
directly, so a refresh in a run updates them for your own CLI too.

The runner never copies a file back. A copy-back would let a prompt-injected step plant a login
for another account in your home. Your own CLI would then sign in to that account.

A login that a step refreshes is therefore deleted with the run. Relying on a login file that
rotates has these costs:

- **Codex.** It refreshes its tokens before a run continues when `last_refresh` is more than about
  8 days old, and again after a `401`. It writes them to `auth.json`
  ([CI/CD authentication](https://learn.chatgpt.com/docs/auth/ci-cd-auth)). OpenAI lists another
  machine or job that rotates the token first as a reason that a refresh fails. Treat the refresh
  token as single use (inference).
- **Codex, the cost.** The run's refresh spends the refresh token in your real
  `~/.codex/auth.json`. Your own `codex` and every later run then probably need `codex login`
  again.
- **Codex, the fix.** OpenAI calls an API key the right way to authenticate automation. Use
  `OPENAI_API_KEY` in `credentials`, and the runner logs Codex in with it. If you keep the ChatGPT
  login, use `slots: 1`, so that two runs never refresh one login together. Also use `codex` on
  that machine often enough that `last_refresh` stays recent.
- **Pi.** It saves refreshed OAuth credentials with `AuthStorage.modify` in `auth.json`. Whether
  the provider invalidates the old refresh token depends on the provider, so treat Pi like Codex
  (inference). Use the provider's API key variable in `credentials` instead.
- **Claude Code and `agy`.** The runner copies nothing for them, so nothing refreshes.

Nobody ran a Codex or Pi refresh on a logged-in Mac for this page. How often a refresh happens
in practice is not measured.
