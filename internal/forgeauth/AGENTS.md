# internal/forgeauth

A step's forge credentials, scoped to the job's repository.

## Owns

- `internal/forgeauth`: `StepEnvironment`, the forge variables every step gets
  (`JIDOKA_FORGE_HOST`, `JIDOKA_FORGE_KIND`, `JIDOKA_FORGE_TOKEN`, `JIDOKA_FORGE_API_URL`, and
  `GH_TOKEN`, `GITHUB_TOKEN` and `GH_HOST` on GitHub), and the git credential helper with
  `GitSettings`, the git settings that install it, which the runner's own git uses to fetch a
  checkpoint's base.

## Invariants

- No credential goes into git configuration files, command arguments or remote URLs. The token
  is only in the environment, and the helper reads it from `JIDOKA_FORGE_TOKEN`, so a fresh
  token between steps reaches it.
- The helper answers only for https on the repository's own host and path. It first resets
  every broader helper and extra header from the user's git config.
  `TestCredentialHelperShellSnippetScoping` and
  `TestGitCredentialFillResetsGlobalHelpersAndScopesCredentials` check this with real git.
- The host and path are written into a shell snippet, so only a `RepoRef` that
  `forge.ParseRepo` gives back unchanged may reach it. A token with a line break or NUL is
  refused.
- `TokenVariables` lists every variable that holds the token. A new one goes there too, so a new
  token replaces each and a script can strip them all.
- It is on the runner side: it imports only runner packages and the shared kernel.
  `TestImportsFollowTheDependencyRule` in [archtest](../archtest/AGENTS.md) enforces it.

## Tests

- `go test ./internal/forgeauth` (contract). It runs real git with its own `GIT_CONFIG_GLOBAL`
  and makes no commits.
