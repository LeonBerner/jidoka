# Credentials

Credentials live on runners. The control plane never holds a credential a step uses.

A credential is a list of environment variable names that a tool already reads, passed
through unchanged with `env` in `runner.yaml`. So keys, service accounts, federation and
cloud providers need no special handling. On a Kubernetes runner the same variables live in
one Secret. See [Runners](runners.md#what-steps-can-use).

```yaml
env: [ANTHROPIC_API_KEY, LINEAR_API_KEY]
```

Every step of every pipeline on that runner gets these variables. Run pipelines that need
different credentials on different runners.

## GitHub token scopes

With a [GitHub App](github-app.md), each run gets its own token for its repository, which
lasts an hour, and the rest of this section does not apply.

Without one, steps get the runner's `GH_TOKEN`, so `gh` and `git` can clone, push and open
pull requests.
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
their job Secret, so this local token check does not apply to them.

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
| Claude Code | Nothing. Its login is in the macOS keychain, which a private `HOME` cannot reach | `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` in `env` | [Claude Code authentication](https://code.claude.com/docs/en/authentication) |
| Codex | `.codex/auth.json` | `OPENAI_API_KEY` in `env` | [Codex authentication](https://learn.chatgpt.com/docs/auth) and `AuthCredentialsStoreMode` in `codex-rs/config/src/types.rs` |
| Pi | `.pi/agent/auth.json` | The provider's API key variable in `env` | [Pi configuration](https://github.com/badlogic/pi-mono/blob/main/packages/coding-agent/docs/configuration.md) |
| Antigravity (`agy`) | Nothing. Its login is in the keychain | `GEMINI_API_KEY` in `env`, with `.gemini/antigravity-cli/settings.json` in `login.copy` | [agy installation and auth](https://antigravity.google/docs/install.md) |

Codex keeps its login in `auth.json` only when `cli_auth_credentials_store` is `file`, which
is its default. If you set it to `keyring` or `auto`, the login may be in the keychain and
nothing is copied. A login file that is missing is skipped. With `OPENAI_API_KEY` in `env` as
well, the run's copy of `auth.json` is replaced by a login with the key, since `codex exec`
reads no key from its environment. A login run without the sandbox uses your own home, so the
runner logs nothing in there, and Codex uses your own login. The `agy` row is from its
documentation, since no run here used `agy`.

### Create the Claude token

Only a sandboxed login run needs this. Without the sandbox, Claude Code uses your own login.

On the machine that has your Claude subscription, run `claude setup-token`, sign in in the
browser and copy the token it prints. It lasts one year, and Claude Code does not save it
anywhere. Export it for the runner and name it in `env`:

```sh
export CLAUDE_CODE_OAUTH_TOKEN=<the token>
```

```yaml
env: [CLAUDE_CODE_OAUTH_TOKEN]
login: true
sandbox:
  enabled: true
```

Claude Code sends it as `Authorization: Bearer` from a private `HOME` (see the spike results).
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
  `OPENAI_API_KEY` in `env`, and the runner logs Codex in with it, as [Spike results](#spike-results)
  shows `codex exec` reads no key from its environment. If you
  keep the ChatGPT login, use `slots: 1`, so two runs never refresh one login together, and use
  `codex` on that machine often enough that `last_refresh` stays recent.
- **Pi.** It saves refreshed OAuth credentials with `AuthStorage.modify` in `auth.json`. Whether
  the provider invalidates the old refresh token depends on the provider, so treat it like
  Codex (inference). Use the provider's API key variable in `env` instead.
- **Claude Code and `agy`.** Nothing is copied, so nothing is refreshed.

No Codex or Pi refresh has been run on a logged-in Mac for this page, so how often one
happens in practice is not measured.

## Spike results

Run on 2026-11-09 on macOS with Claude Code 2.1.319 and Codex 0.157.1. Credential tests
used fake values against a local server that recorded the headers and returned 401, so
they show what each tool sends, not a completed model turn.

| Test | Result |
| --- | --- |
| `codex app-server` with `OPENAI_API_KEY`, private home | No credentials sent, `account` is null |
| `codex login --with-api-key` into a private home, then `codex app-server` | `Authorization: Bearer` with the key, account type `apiKey` |
| Claude with `ANTHROPIC_API_KEY`, private home | Sent as `x-api-key` |
| Claude with `CLAUDE_CODE_OAUTH_TOKEN`, private home | Sent as `Authorization: Bearer`. Repeated on 2026-12-07 with Claude Code 2.1.332 |
| `claude auth status` with a private `HOME` on a logged-in Mac | Not logged in |
| `codex login status` with a private `CODEX_HOME` on a logged-in Mac | Not logged in. The directory must exist first |

Repeated on 2026-12-13 on Linux with Codex 0.177.4, for `codex exec --json
--skip-git-repo-check --dangerously-bypass-approvals-and-sandbox`, the command a Codex step
runs. Each run had an empty private `HOME` and `CODEX_HOME`, a fake key, and
`openai_base_url` pointed at the recording server in `config.toml`.

| Test | Result |
| --- | --- |
| `codex exec` with `OPENAI_API_KEY`, private home | No credentials sent. Without the server in `config.toml` it stops with `Not logged in. Run codex login or set CODEX_API_KEY.` |
| `codex exec` with `CODEX_API_KEY`, private home | `Authorization: Bearer` with the key |
| `codex login --with-api-key` with the key on stdin, then `codex exec` | `Authorization: Bearer` with the key. `auth.json` holds `"auth_mode": "apikey"` and the key |
| `codex login --with-api-key`, then `codex exec` with a different `OPENAI_API_KEY` | `Authorization: Bearer` with the login's key: the variable is ignored |
| The runner's workspace setup with `OPENAI_API_KEY`, then `codex exec` in the step's environment | `Authorization: Bearer` with the key |

So the runner logs Codex in: before the first step, when `OPENAI_API_KEY` is set and `codex` is
on the runner's `PATH`, it pipes the key to `codex login --with-api-key` with the steps' `HOME`
and `CODEX_HOME`. The key is never on a command line. A failed login fails the run.
