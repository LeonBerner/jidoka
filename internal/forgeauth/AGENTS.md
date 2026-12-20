# internal/forgeauth

A step's forge credentials. A step gets one token for the job's repository, and one token for
each other repository that it can read. The run's agents get a token that only reads the job's
repository.

## Owns

- `internal/forgeauth`: `StepEnvironment`, which gives the forge variables that every step
  gets. These are `JIDOKA_FORGE_HOST`, `JIDOKA_FORGE_KIND`, `JIDOKA_FORGE_TOKEN` and
  `JIDOKA_FORGE_API_URL`. On GitHub they also include `GH_TOKEN`, `GITHUB_TOKEN` and `GH_HOST`.
- `ReadTokenVariable` for each `Readable`.
- `AgentEnvironment` and `ForAgent`, for the agents' token (`JIDOKA_FORGE_AGENT_TOKEN`).
- The git credential helper.

## Invariants

- **Token only in the environment.** No credential goes into git configuration files, command
  arguments or remote URLs, because those leak into logs and files. The helper reads the token
  from `JIDOKA_FORGE_TOKEN`. On a local or Docker runner the token is a placeholder, and the
  [egress proxy](../egress/AGENTS.md) fills it in.
- **Scoped helper.** The helper answers only for https on the host and path of the job's
  repository and of each `Readable`. Each repository gets its own token
  (`TestTheHelperGivesEachRepositoryItsOwnToken`). The helper first resets every broader helper
  and extra header from the user's git config, so no other credential reaches the forge.
  `TestCredentialHelperShellSnippetScoping` and
  `TestGitCredentialFillResetsGlobalHelpersAndScopesCredentials` check this with real git.
- **Safe input.** `StepEnvironment` writes the host and path into a shell snippet. Only a
  `RepoRef` that `forge.ParseRepo` gives back unchanged can reach it, so no value can inject
  shell. `StepEnvironment` and `AgentEnvironment` refuse a token with a line break or NUL.
- **Strip with `HoldsToken`.** `TokenVariables` lists every variable that holds the job's token.
  `HoldsToken` also knows the variables of the other repositories, and `AgentTokenEnv`. To strip
  a step's tokens, ask `HoldsToken`, because it is the only complete list.
- **Agents read only.** `ForAgent` puts `AgentTokenEnv`, the token that only reads, in each of
  `TokenVariables`, and then drops `AgentTokenEnv`. An agent's git and gh then send that token.
  Without `AgentTokenEnv`, `ForAgent` leaves the environment unchanged
  (`TestAnAgentSendsTheTokenThatOnlyReads`).

## Tests

- `go test ./internal/forgeauth` (contract). It runs real git with its own `GIT_CONFIG_GLOBAL`
  and makes no commits.
