# internal/forgeauth

A step's forge credentials: one for the job's repository, one that only reads it for the run's
agents, and one for each other repository that the step can read.

## Owns

- `internal/forgeauth`: `StepEnvironment`, which gives the forge variables that every step gets.
  These are `JIDOKA_FORGE_HOST`, `JIDOKA_FORGE_KIND`, `JIDOKA_FORGE_TOKEN` and
  `JIDOKA_FORGE_API_URL`, and on GitHub also `GH_TOKEN`, `GITHUB_TOKEN` and `GH_HOST`.
- `ReadTokenVariable` for each `Readable`.
- `AgentEnvironment` and `ForAgent` for the agents' token (`JIDOKA_FORGE_AGENT_TOKEN`).
- The git credential helper.

## Invariants

- No credential goes into git configuration files, command arguments or remote URLs. The token
  is only in the environment, and the helper reads it from `JIDOKA_FORGE_TOKEN`. On a local or
  Docker runner it is a placeholder, which the [egress proxy](../egress/AGENTS.md) fills in.
- The helper answers only for https on the host and path of the job's repository and of each
  `Readable`, each with its own token (`TestTheHelperGivesEachRepositoryItsOwnToken`). It first resets
  every broader helper and extra header from the user's git config.
  `TestCredentialHelperShellSnippetScoping` and
  `TestGitCredentialFillResetsGlobalHelpersAndScopesCredentials` check this with real git.
- `StepEnvironment` writes the host and path into a shell snippet. So only a `RepoRef` that
  `forge.ParseRepo` gives back unchanged can reach it. `StepEnvironment` and `AgentEnvironment`
  refuse a token with a line break or NUL.
- `TokenVariables` lists every variable that holds the job's token. `HoldsToken` also knows the
  variables of the other repositories, and `AgentTokenEnv`. To strip a step's tokens, ask `HoldsToken`.
- `ForAgent` puts `AgentTokenEnv`, the token that only reads, in each of `TokenVariables`, and
  then drops `AgentTokenEnv`. So an agent's git and gh send that token. Without it the environment is unchanged
  (`TestAnAgentSendsTheTokenThatOnlyReads`).

## Tests

- `go test ./internal/forgeauth` (contract). It runs real git with its own `GIT_CONFIG_GLOBAL`
  and makes no commits.
