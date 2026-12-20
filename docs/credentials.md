# Credentials

Credentials live on runners. The control plane never holds a credential a step uses.

A credential is an environment variable that a tool already reads, such as `ANTHROPIC_API_KEY`.
`runner.yaml` gives it to steps in one of two ways:

- `credentials` keeps the value with the runner. Steps hold a placeholder. Use it for a key that a
  tool sends over HTTPS to hosts you can name. Local, Docker and Kubernetes runners have it.
- `env` passes the variable through unchanged, and every step can read it. Use it for everything
  else: settings, a key a tool signs requests with, such as AWS credentials, and a service account
  file's path.

On a Kubernetes runner both name keys of one Secret. An E2B runner has only `env`. See [Runners](runners.md#what-steps-can-use).

Every step of every pipeline on a runner gets its credentials. Run pipelines that need
different credentials on different runners.

## Keep keys out of steps

```yaml
credentials:
  - name: ANTHROPIC_API_KEY
    hosts: [api.anthropic.com]
  - name: OPENAI_API_KEY
    hosts: [api.openai.com, chatgpt.com]
    file: /etc/jidoka/openai.key
```

| Key | Meaning |
| --- | --- |
| `name` | The variable a step sees, with a placeholder in it. It cannot be in `env` too |
| `hosts` | The HTTPS hosts that may receive the value, each with an optional port. No wildcards |
| `file` | A file that holds the value, which is one line. The runner reads it at each use, so a new key applies to the next request. Without it, the value is the runner's own variable `name`. A Kubernetes runner has no `file`: the value is the Secret's key `name` |

The runner serves a proxy to its steps and sets the variables tools find it by. It ends TLS for the
hosts a credential is bound to, with a certificate authority of its own that only steps trust, puts
the value in place of the placeholder and sends the request on. It tunnels every other connection
without reading it. The forge token works the same way on its own, bound to the forge's hosts, so
it needs no entry.

On a Kubernetes runner the cluster's egress proxy does this instead. It holds the keys of the
Secret, and the runner registers each run with it before the run's Job starts: a password, the run's
forge token, and a placeholder of the run's own for each token and key. So a Kubernetes run's
placeholders work for that run alone, as a local or Docker run's do.

- A request that carries a placeholder to a bound host of another credential gets a 403, and the
  runner's log names the host.
- The value goes into headers, a Basic password, and query parameters whose name ends in `key` or
  `token`. It never goes into a body, a path or another parameter, which a host could publish.
- A runner whose variable is unset or whose file it cannot read does not start.
- If you send a tool to a gateway with a setting such as `ANTHROPIC_BASE_URL`, list the gateway's
  host instead of the vendor's, and pass the setting in `env`.

### What this does not stop

- **A step can use a credential during its run.** It can spend on the key or call the forge. Set
  spend limits, and limit what the token allows.
- **A step that can read the runner can read the credentials.** That is a local runner with neither
  the [sandbox](runners.md#sandboxing-local-runs) nor
  [`step_users`](runners.md#running-steps-as-another-user). On macOS, prefer `file` to an exported
  variable, because a step can read the environment of the program that started the runner. See
  [The local sandbox](../SECURITY.md#the-local-sandbox).
- **A login is not a credential.** [Login mode](#login-mode) gives steps the login itself.

### Which tools work behind the proxy

Each tool ran with only a placeholder behind a test proxy that answered as the vendor's API. So
this shows what each tool sends and accepts. No run with a real key has been made for this page.

| Tool | Versions | Works | Header with the key |
| --- | --- | --- | --- |
| Claude Code | 2.1.339, 2.1.345 | Yes, with `ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN` | `x-api-key` or `Authorization: Bearer` |
| Codex | 0.174.0 | Yes. It sends its key to `chatgpt.com` as well as to `api.openai.com` | `Authorization: Bearer` |
| Pi | 1.10.0 | Yes | As the provider's |
| Antigravity (`agy`) | 1.5.32 | Yes, with `"modelProvider": "gemini"` in `.gemini/antigravity-cli/settings.json`. Bind `GEMINI_API_KEY` to `generativelanguage.googleapis.com` | `x-goog-api-key` |
| `git` | 2.39.5, 2.54.0 | Yes | `Authorization: Basic` |
| `gh` | 2.102.0, 2.107.0 | Yes | `Authorization: token` |

All of them ran on Linux in the runner image. Claude Code, `git` and `gh` ran on macOS too.

Two kinds of tool do not work with a placeholder, so their key has to go in `env`:

- One that checks the key's format before it sends it, or signs requests with the key.
- One that ignores `HTTPS_PROXY`, or does not trust the certificates in `SSL_CERT_FILE`,
  `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE` or `GIT_SSL_CAINFO`. On macOS that includes a Go
  program built for a Go older than 1.27.

## GitHub token scopes

With a [GitHub App](github-app.md), each run gets its own token for its repository, which
lasts an hour, and the rest of this section does not apply.

Without one, steps use the runner's `GH_TOKEN`, so `gh` and `git` can clone, push and open
pull requests. On a local, Docker or Kubernetes runner they hold a placeholder for it. On E2B they hold the token.
`jidoka runner check` and `jidoka runner start` print one warning if a classic token
reports scopes beyond `repo` (private repositories), `public_repo` (public repositories)
and `workflow` (changes to `.github/workflows/`). The warning names the extra scopes, such
as `delete_repo` or `admin:public_key`: any step can use these permissions too.

They also print one warning if a classic token lacks `workflow`, because GitHub refuses a
push that changes `.github/workflows/` without it. Add the scope with
`gh auth refresh -s workflow`.

Use a token limited to the repositories the bot works on. Fine-grained tokens do
not report OAuth scopes, so they produce no scope warning. A missing warning is
not a check of their repository permissions. The token value is never printed,
and the warning does not stop the runner. If GitHub cannot report scopes, the
runner continues without a scope warning. Kubernetes runners use the token in
their Secret, which only the egress proxy holds, so this local token check does not apply to them.

### Which token an agent gets

A step that pushes or opens a pull request needs a token that writes, and an agent does not: it
reads issues, pull requests, checks and the repository, and Jidoka's own commands do the writing.
So each run has two tokens for its repository, and an agent gets the one that only reads. The
forge then refuses a push, a comment or a merge whatever command the agent makes it with, and
`git fetch`, `gh pr view`, `gh pr diff`, `gh pr checks`, `gh run view --log-failed` and
`gh issue view` keep working.

| Step | The token |
| --- | --- |
| A `run:` step, such as `publish.sh` | The run's token, which writes. `jidoka push` and `jidoka pr open` use it |
| An `agent:` step | The token that only reads, in place of the run's |
| An agent a script starts with `jidoka agent` or `jidoka agent-log` | The token that only reads. The script keeps the run's |
| An eval job's `agent:` step, and the merge gate's agent | None |

Where the token that only reads comes from:

| Forge | The token that only reads |
| --- | --- |
| GitHub, with a [GitHub App](github-app.md) | One made for the run, with `contents`, `pull_requests`, `issues`, `checks`, `statuses` and `actions` at `read`. It lasts an hour, and is refreshed as the run's is |
| GitHub, without an app | The runner's `JIDOKA_READ_TOKEN`, a token you make that only reads the repositories the bot works on. Jidoka cannot narrow a `GH_TOKEN`. Without one, agents keep `GH_TOKEN` and the runner warns when it starts. A Kubernetes runner has no such setting |
| [Forgejo](forgejo.md) | None: Forgejo cannot narrow the bot's token, so agents keep it |

Steps get the token that only reads as `JIDOKA_FORGE_AGENT_TOKEN`, a placeholder on a local,
Docker or Kubernetes runner, and `jidoka agent` puts it in `JIDOKA_FORGE_TOKEN`, `GH_TOKEN` and
`GITHUB_TOKEN` before it starts the agent. An agent that cannot push also cannot open the pull
request, so the shipped `publish.sh` opens it from what `agents/publish.md` writes.

This stops an agent's own push. It does not stop all of them:

- **A script holds the token that writes while its agent runs.** An agent may be able to read it
  from that process, such as from `/proc` on Linux or with `ps` on macOS.
- **A later step runs what an agent left.** An agent can change a script, a build file or a check
  in the workspace that a later step runs with the token that writes. `jidoka push` itself runs no
  hook, filter, fsmonitor or other program the repository's `.git` names.
- **A local runner without the sandbox** gives steps the user's own `gh` login and SSH keys.

The [push guard and the tripwire](factory.md#push-guard) and the forge's branch rules stay the
backstop.

### The home repository's token

A run whose project has a [home repository](configuration.md#home-repositories) holds a second
token, to clone it with. `git` gets each token only for its own repository.

| Forge | The token | Can it write? |
| --- | --- | --- |
| GitHub, with a [GitHub App](github-app.md) | One made for the run, with `contents: read` on the home repository alone. It lasts an hour | No |
| GitHub, without an app | The runner's `GH_TOKEN`, which must reach the home repository | Where that token can. Jidoka cannot narrow it |
| [Forgejo](forgejo.md) | The bot's own token | Where the bot can. Give the bot read access only, if no job works in the home repository |

Local, Docker and Kubernetes runners keep both tokens from steps, with a placeholder for each.
Steps on E2B hold the tokens themselves.

A run of a job in a home repository can read
[the projects that name it](factory.md#the-projects-of-a-home-repository), and the same table holds
for them. With a GitHub App, one token is made for all the projects of one owner: it has
`contents: read` on those repositories and nothing else. `git` still gets it only for those
repositories.

A [linked job of work planned in a home repository](factory.md#the-other-linked-jobs-of-the-same-work)
gets the same tokens for the home's other projects, and reads the open branches of the work's other
linked jobs with them. It can push to none of them. An ordinary job in a project, a merge gate run and
an eval job get no token for any project.

## Which credential to use

| Credential | Team runner | Own machine, own work | Notes |
| --- | --- | --- | --- |
| Anthropic API key, `ANTHROPIC_API_KEY` | Yes | Yes | Billed to the key owner |
| Bedrock, Google Cloud or Foundry variables | Yes | Yes | Billed through the provider |
| OpenAI API key, `OPENAI_API_KEY` | Yes | Yes | `codex exec` ignores it, so the runner pipes it to `codex login --with-api-key` in the run's private home before the first step |
| Claude login, `login: true` | No | Yes | Local runners without the sandbox only: the step uses your real home and keychain. With the sandbox, use the token below |
| Claude `setup-token`, `CLAUDE_CODE_OAUTH_TOKEN` | No | Yes | Lasts one year, so a run never refreshes it. Local or Kubernetes. Needed for Claude Code in a sandboxed login run |
| ChatGPT login, `login: true` | No | Yes | Local runners only, with `slots: 1`. With the sandbox, a refresh in a run can break your own login, see [Login mode](#login-mode) |
| Pi login, `login: true` | No | Yes | Local runners only. Same risk as the ChatGPT login, with the sandbox |

This table is a reading of the vendor pages below, not legal advice. Check your own
agreement with each provider.

*   Anthropic says OAuth is for ordinary use by subscription purchasers. Its advertised
    plan limits assume individual use. API keys are for products and for customers'
    authorized users. See [Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance).
*   OpenAI calls API keys the right way to authenticate automation. A ChatGPT login in CI
    needs a trusted private runner, one machine or one job stream at a time, and no public
    repositories. See [CI/CD authentication](https://learn.chatgpt.com/docs/auth/ci-cd-auth)
    and [access tokens](https://learn.chatgpt.com/docs/enterprise/access-tokens).

## Login mode

`login: true` in `runner.yaml` lets a local runner's steps use logins made on that machine.
What a step gets depends on the [sandbox](runners.md#sandboxing-local-runs).

- **Without the sandbox**, a step runs as the OS user and can already read and write the whole
  home. It gets the real `HOME`, `USER` and `LOGNAME`, so git, `gh`, `ssh` and Claude Code's
  keychain login work as they do in your terminal. Nothing is copied, and
  `login.copy` is an error.
- **With `sandbox.enabled: true`**, the sandbox hides your real home, so steps get a private
  `HOME`, as in every other mode, and the runner seeds it. Before the first step it copies the
  files below into it, outside the sandbox. It copies contents only, and it refuses a source that
  is a symbolic link or not a regular file, so a link in your home never leads a copy somewhere
  else. A step that edits a copy changes only its own run. Nothing is ever copied back to your
  home. The rest of this section is about this case.

| Harness | Copied from your home | Otherwise | Source |
| --- | --- | --- | --- |
| Claude Code | Nothing. Its login is in the macOS keychain, which a private `HOME` cannot reach | `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in `credentials` | [Claude Code authentication](https://code.claude.com/docs/en/authentication) |
| Codex | `.codex/auth.json` | `OPENAI_API_KEY` in `credentials` | [Codex authentication](https://learn.chatgpt.com/docs/auth) and `AuthCredentialsStoreMode` in `codex-rs/config/src/types.rs` |
| Pi | `.pi/agent/auth.json` | The provider's API key variable in `credentials` | [Pi configuration](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/docs/configuration.md) |
| Antigravity (`agy`) | Nothing. Its login is in the keychain | `GEMINI_API_KEY` in `credentials`, with `.gemini/antigravity-cli/settings.json` in `login.copy` | [agy installation and auth](https://antigravity.google/docs/install.md) |

Codex keeps its login in `auth.json` only when `cli_auth_credentials_store` is `file`, which
is its default. If you set it to `keyring` or `auto`, the login may be in the keychain and
nothing is copied. A login file that is missing is skipped. With `OPENAI_API_KEY` in `credentials` as
well, the run's copy of `auth.json` is replaced by a login with the key, since `codex exec`
reads no key from its environment. A login run without the sandbox uses your own home, so the
runner logs nothing in there, and Codex uses your own login. The `agy` row is from its
documentation, since no login run here used `agy`.

### Create the Claude token

Only a sandboxed login run needs this. Without the sandbox, Claude Code uses your own login.

On the machine that has your Claude subscription, run `claude setup-token`, sign in in the
browser and copy the token it prints. It lasts one year, and Claude Code does not save it
anywhere. Export it for the runner and name it in `credentials`:

```sh
export CLAUDE_CODE_OAUTH_TOKEN=<the token>
```

```yaml
credentials:
  - name: CLAUDE_CODE_OAUTH_TOKEN
    hosts: [api.anthropic.com]
login: true
sandbox:
  enabled: true
```

Claude Code sends it as `Authorization: Bearer` from a private `HOME`.
It needs a Pro, Max, Ultra, Team or Enterprise plan. Create a new one before the year ends.

### Copy more files

With the sandbox, `login.copy` lists more paths below your home, as a block instead of `true`.
Nothing else is copied. The default is an empty list. Without the sandbox there is no private
home to copy into, so `runner.yaml` is rejected when it sets `login.copy`.

```yaml
login:
  copy: [.claude/skills, .claude/CLAUDE.md]
sandbox:
  enabled: true
```

A path is a file or a directory. A symbolic link anywhere in it, such as a skill linked to
another folder, fails the run before its first step and names the path. A path that does not
exist fails the same way. One run copies at most 64 MiB. `settings.json` and `~/.claude.json`
hold hooks and MCP servers that run as the step, so copy them only when you wrote
every line in them.

### When a login refreshes inside a run

This applies to a sandboxed login run. Without the sandbox, a step edits your real login files
directly, so a refresh in a run updates them for your own CLI too.

The runner never copies a file back. A copy-back would let a prompt-injected step plant a
login for another account in your home, and your own CLI would then sign in to it. So a login
a step refreshes is deleted with the run, and relying on a login file that rotates costs this:

- **Codex.** It refreshes its tokens before a run continues when `last_refresh` is more than
  about 8 days old, and again after a `401`, and it writes them to `auth.json`
  ([CI/CD authentication](https://learn.chatgpt.com/docs/auth/ci-cd-auth)). OpenAI lists
  another machine or job rotating the token first as a reason a refresh fails, so treat the
  refresh token as single use (inference). The run's refresh then spends the refresh token
  in your real `~/.codex/auth.json`, and your own `codex` and every later run probably need
  `codex login` again. OpenAI calls an API key the right way to authenticate automation. Use
  `OPENAI_API_KEY` in `credentials`, and the runner logs Codex in with it, since `codex exec` reads no
  key from its environment. If you
  keep the ChatGPT login, use `slots: 1`, so two runs never refresh one login together, and use
  `codex` on that machine often enough that `last_refresh` stays recent.
- **Pi.** It saves refreshed OAuth credentials with `AuthStorage.modify` in `auth.json`. Whether
  the provider invalidates the old refresh token depends on the provider, so treat it like
  Codex (inference). Use the provider's API key variable in `credentials` instead.
- **Claude Code and `agy`.** Nothing is copied, so nothing is refreshed.

No Codex or Pi refresh has been run on a logged-in Mac for this page, so how often one
happens in practice is not measured.
