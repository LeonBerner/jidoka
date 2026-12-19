# internal/forgeauth

A step's forge credentials: one for the job's repository, one that only reads it for the run's
agents, and one for each other repository it may read.

## Owns

- `internal/forgeauth`: `StepEnvironment`, the forge variables every step gets
  (`JIDOKA_FORGE_HOST`, `JIDOKA_FORGE_KIND`, `JIDOKA_FORGE_TOKEN`, `JIDOKA_FORGE_API_URL`, and
  `GH_TOKEN`, `GITHUB_TOKEN` and `GH_HOST` on GitHub), `ReadTokenVariable` for each `Readable`,
  `AgentEnvironment` and `ForAgent` for the agents' token (`JIDOKA_FORGE_AGENT_TOKEN`), and the git
  credential helper.

## Invariants

- No credential goes into git configuration files, command arguments or remote URLs. The token
  is only in the environment, and the helper reads it from `JIDOKA_FORGE_TOKEN`. On a local or
  Docker runner it is a placeholder, which the [egress proxy](../egress/AGENTS.md) fills in.
- The helper answers only for https on the host and path of the job's repository and of each
  `Readable`, each with its own token (`TestTheHelperGivesEachRepositoryItsOwnToken`). It first resets
  every broader helper and extra header from the user's git config.
  `TestCredentialHelperShellSnippetScoping` and
  `TestGitCredentialFillResetsGlobalHelpersAndScopesCredentials` check this with real git.
- The host and path are written into a shell snippet, so only a `RepoRef` that
  `forge.ParseRepo` gives back unchanged may reach it. A token with a line break or NUL is
  refused.
- `TokenVariables` lists every variable that holds the job's token, and `HoldsToken` knows those of
  the other repositories and `AgentTokenEnv` too. To strip a step's tokens, ask `HoldsToken`.
- `ForAgent` puts `AgentTokenEnv`, the token that only reads, in each of `TokenVariables` and drops
  it, so an agent's git and gh send that token. Without it the environment is unchanged
  (`TestAnAgentSendsTheTokenThatOnlyReads`).

## Tests

- `go test ./internal/forgeauth` (contract). It runs real git with its own `GIT_CONFIG_GLOBAL`
  and makes no commits.
