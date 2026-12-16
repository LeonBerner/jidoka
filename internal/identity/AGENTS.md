# internal/identity

Who can act: team members, their forge accounts, their browser sessions, invites, API tokens
and GitHub sign-in.

## Owns

- `internal/identity`: the tables `users`, `forge_accounts`, `sessions`, `invites`, `tokens`,
  `auth_state`, `oauth_transactions` and `sign_in_limits`, and the roles and scopes a token or
  user can have.

## Invariants

- No other module reads or writes these tables. Identity reaches the fleet only through its
  `Runners` interface ([`internal/archtest`](../archtest/imports_test.go)).
- A token is stored only as its SHA-256 hash. The plaintext is returned once
  (`TestTokensAuthenticateByHashOnly`).
- A token with `expires_at` stops working at that time, and its sessions with it.
  `PruneExpiredAuth` deletes it (`TestAnExpiringTokenStopsWorkingAndIsPruned`).
- Revoking or regenerating a token revokes its sessions and removes its runner in one
  transaction. If the runner cannot be removed, the token stays valid
  (`TestATokenStaysValidWhenItsRunnerCannotBeForgotten`).
- A token name belongs to one token and the tokens regenerated from it. A new token never takes
  a name a revoked token had (`ErrTokenNameUsed`, `TestATokenNameIsNeverReused`), so a runner's
  runs never pass to a token made later. A role identity does not know gets `ScopeNone`, which
  allows nothing.
- A token belongs to the user shown its secret (`tokens.created_by`, from the `Maker` that made
  or regenerated it), or to no one when made on the host. Disabling a user revokes the tokens
  they own in the same transaction (`TestDisablingAUserRevokesTheTokensTheyOwn`). Changing
  their role revokes each owned token the new role could not hold: for anyone but an admin, a
  runner token or an operator token that can do more than the role (`mayHold`,
  `TestDemotingAUserRevokesTheTokensTheirRoleCannotHold`).
- `ActsFor` is the user a caller acts for, the same owner a token they make gets.
  `MayStartJobs` is true only for a user who exists, is not disabled and has a role that starts
  jobs; the schedule asks it before an automation that user saved starts a job.
- A person is found by their forge account's ID, never its login, which only caches the name
  it had when last seen. Signing in finds them by their github.com account, refreshes its login,
  and gives a new person theirs in the same transaction that makes them, as the first admin or
  through an invite (`TestSignInKeepsEachPersonsGitHubAccount`).
- A person has at most one account on each forge, and an account belongs to one person
  (`ErrAccountTaken`, `TestAForgeAccountBelongsToOnePerson`). Linking an account on a forge
  replaces the one they had there (`TestAnAdminLinksAndUnlinksAForgeAccount`). Only signing in
  sets the github.com account, so linking and unlinking refuse it (`ErrSignInAccount`,
  `TestTheGitHubAccountComesOnlyFromSigningIn`).
- A change to a user's role or status keeps at least one active admin (`ErrLastAdmin`,
  `TestConcurrentUpdateUserLastAdminPreserved`).
- Only a GitHub sign-in adds a user. `UserByGitHubID` and `UserByEmail` find one for the proxy
  in front, and an email two active users hold names neither (`ErrSeveralUsers`,
  `TestAMemberIsFoundByGitHubIDOrByAnEmailNoOneElseHolds`).
- An email is stored and compared with only `A` to `Z` lowered (`lowerEmail`), never by
  `strings.ToLower` or SQL's `LOWER`, which fold `İ` into `i` and the Kelvin sign into `k`
  (`TestAnEmailNamesOnlyTheAddressWithItsLetters`).
- An OAuth transaction is consumed once (`TestConcurrentConsumeOAuthTransactionSingleUse`).
- `AllowSignIn` limits each address's attempts to sign in with a token bucket in
  `sign_in_limits`, so the limit holds across every replica
  (`TestTheSignInLimitHoldsAcrossProcesses`, [ADR 0018](../../docs/adr/0018-a-stateless-api-tier.md)).
  An IPv6 address shares a bucket with its /64, but one that carries an IPv4 address, written as
  IPv6 or by NAT64, counts as that IPv4 address (`TestTheSignInLimitCountsAnIPv6AddressByIts64`).

## Tests

- `go test ./internal/identity` (contract, on SQLite; set `TEST_POSTGRES_URL` for PostgreSQL)
