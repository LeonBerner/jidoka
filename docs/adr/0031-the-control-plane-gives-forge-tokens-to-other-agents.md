# 0031: The control plane gives forge tokens to other agents

*   **Status:** Accepted
*   **Date:** 2026-12-23
*   **Issue:** [#655](https://github.com/LeonBerner/jidoka/issues/655)

## Context

A host that runs Jidoka often runs other coding agents too, such as Claude Code sessions in a
terminal. Those agents use `git` and `gh`, and they cannot get a token of Jidoka's GitHub App. The
operator must write a script that signs a request with the key of the app.

The key makes tokens for every repository that the app is installed on. With
`github.app.private_key_command`, the login of a password manager stands behind the key, and that
login can often read more than the key.

## Options

| | The running control plane makes the tokens (chosen) | A command reads the key itself |
| --- | --- | --- |
| What an agent's shell needs | A Jidoka token for a few repositories | The key, or the login of the password manager |
| Who limits the agent | The control plane | Nobody |
| One agent loses its access | Revoke its Jidoka token | Change the key |
| A record of who got a token | The audit log | None |
| While the control plane is stopped | Only the tokens in git's cache work, for an hour at most | Works |

## Decision

- **A token of its own.** `jidoka token create <name> --forge-read owner/name` makes a forge access
  token. Its role is `forge`, and it holds the repositories that it can read. It cannot call another
  method, sign in, use MCP or take runs.
- **No other token gets this power.** Not even a full operator token can call the method
  (`ACCESS_FORGE`). A token from before this decision therefore gains nothing. The audit log also
  names the agent that asked.
- **The limit is in the control plane.** The agent runs the command, so a flag of the command cannot
  limit the agent.
- **Read only.** The method makes a token with `forge.ScopeRead`, the permissions that the agents of
  a run have. A token that writes can push to a job's branch and merge, which goes around the push
  guard and the merge gate. Write access needs a decision of its own.
- **Only projects.** The app can be installed on more repositories than Jidoka works on. The control
  plane refuses a repository that is not a project.
- **Git keeps the tokens.** `git credential-cache` already holds credentials in memory until they
  expire. Jidoka adds no cache file, keychain code or helper process. The control plane makes a new
  token for each request, so it never gives out one that is about to expire.
- **The command never reads `config.yaml`.** Git runs a credential helper in the folder of the
  repository. A repository could hold a `config.yaml` that names another control plane, and the
  command would send the Jidoka token there. The address comes from `--url`, from `JIDOKA_URL` or
  from the default.
- **The helper tells git to stop when it gets no token.** Otherwise git asks for a password, and an
  agent waits without end.

## Consequences

- An agent cannot get a new token while the control plane is stopped. The first request after a
  restart works again.
- The limits hold only for an agent with an OS user of its own. An agent that runs as the user of the
  control plane can open the database, or change `private_key_command` and reload.
- The agent holds the forge token itself, not a placeholder. A prompt injection can send it
  elsewhere, where it works until it expires.
- When an operator revokes a forge access token, the tokens that the agent already has work until
  they expire.
- Forgejo cannot make a token that only reads, so the method works only for GitHub.
