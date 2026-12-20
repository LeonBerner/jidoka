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
- Identity stores a token only as its SHA-256 hash. It returns the plaintext once
  (`TestTokensAuthenticateByHashOnly`).
- A token with `expires_at` stops working at that time, and its sessions stop with it.
  `PruneExpiredAuth` deletes it (`TestAnExpiringTokenStopsWorkingAndIsPruned`).
- Revoking or regenerating a token revokes its sessions and removes its runner in one
  transaction. If identity cannot remove the runner, the token stays valid
  (`TestATokenStaysValidWhenItsRunnerCannotBeForgotten`).
- A token name belongs to one token and the tokens regenerated from it. A new token never takes
  a name that a revoked token had (`ErrTokenNameUsed`, `TestATokenNameIsNeverReused`). So a
  runner's runs never pass to a token made later. A role that identity does not know gets
  `ScopeNone`, which allows nothing.
- A token belongs to the user who was shown its secret (`tokens.created_by`, from the `Maker`
  that made or regenerated it). A token made on the host belongs to no one. Disabling a user
  revokes the tokens that they own in the same transaction
  (`TestDisablingAUserRevokesTheTokensTheyOwn`). Changing their role revokes each owned token
  that the new role could not hold (`mayHold`,
  `TestDemotingAUserRevokesTheTokensTheirRoleCannotHold`). For anyone but an admin, such a token
  is a runner token, or an operator token that can do more than the role.
- `ActsFor` is the user that a caller acts for. A token that the caller makes gets the same owner.
  `MayStartJobs` is true only for a user who exists, is not disabled and has a role that starts
  jobs. The schedule asks it before an automation that the user saved starts a job.
- Identity finds a person by their forge account's ID, never by its login. The login only caches
  the name that the account had when identity last saw it. Signing in finds the person by their
  github.com account and refreshes its login. For a new person, signing in records that account in
  the same transaction that makes the person, as the first admin or through an invite
  (`TestSignInKeepsEachPersonsGitHubAccount`).
- A person has at most one account on each forge, and an account belongs to one person
  (`ErrAccountTaken`, `TestAForgeAccountBelongsToOnePerson`). Linking an account on a forge
  replaces the one they had there (`TestAnAdminLinksAndUnlinksAForgeAccount`). Only signing in
  sets the github.com account, so linking and unlinking refuse it (`ErrSignInAccount`,
  `TestTheGitHubAccountComesOnlyFromSigningIn`).
- A change to a user's role or status keeps at least one active admin (`ErrLastAdmin`,
  `TestConcurrentUpdateUserLastAdminPreserved`).
- Only a GitHub sign-in adds a user. `UserByAccount` and `UserByEmail` find a user for the proxy
  in front. An email that two active users hold names neither of them (`ErrSeveralUsers`,
  `TestAMemberIsFoundByGitHubIDOrByAnEmailNoOneElseHolds`).
- Identity stores and compares an email with only `A` to `Z` lowered (`lowerEmail`). It never
  uses `strings.ToLower` or SQL's `LOWER`, which fold `İ` into `i` and the Kelvin sign into `k`
  (`TestAnEmailNamesOnlyTheAddressWithItsLetters`).
- Identity consumes an OAuth transaction once (`TestConcurrentConsumeOAuthTransactionSingleUse`).
- `AllowSignIn` limits each address's attempts to sign in with a token bucket in
  `sign_in_limits`, so the limit holds across every replica
  (`TestTheSignInLimitHoldsAcrossProcesses`, [ADR 0018](../../docs/adr/0018-a-stateless-api-tier.md)).
  An IPv6 address shares a bucket with its /64. But an IPv6 address that carries an IPv4 address,
  written as IPv6 or by NAT64, counts as that IPv4 address
  (`TestTheSignInLimitCountsAnIPv6AddressByIts64`).

## Tests

- `go test ./internal/identity` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set)
