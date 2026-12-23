# internal/identity

The identity module says who can act. It keeps team members, their forge accounts, their browser
sessions, invites, API tokens and GitHub sign-in.

## Owns

- `internal/identity`: the roles and scopes that a token or a user can have, and these tables:
  `users`, `forge_accounts`, `sessions`, `invites`, `tokens`, `auth_state`,
  `oauth_transactions` and `sign_in_limits`.

## Invariants

### Ownership

- **The tables are private.** No other module reads or writes these tables. Identity reaches the
  fleet only through its `Runners` interface, so it imports no runner code. Held by
  [`internal/archtest`](../archtest/imports_test.go).

### Tokens

- **Hashes only.** Identity stores a token only as its SHA-256 hash. It returns the plaintext
  once. Held by `TestTokensAuthenticateByHashOnly`.
- **Expiry.** A token with `expires_at` stops working at that time, and its sessions stop with
  it. `PruneExpiredAuth` deletes it. Held by `TestAnExpiringTokenStopsWorkingAndIsPruned`.
- **Revoke in one transaction.** Revoking or regenerating a token revokes its sessions and
  removes its runner in one transaction. If identity cannot remove the runner, the token stays
  valid, so no runner outlives its token. Held by
  `TestATokenStaysValidWhenItsRunnerCannotBeForgotten`.
- **Names are never reused.** A token name belongs to one token and the tokens regenerated from it.
  A new token never takes a name that a revoked token had (`ErrTokenNameUsed`), so a runner's runs
  never pass to a token made later. Held by `TestATokenNameIsNeverReused`.
- **A forge access token has an owner.** `RoleForge` holds no scope and mixes with no other role. Not
  even a token from before roles acts as one. It names at least one repository. Nobody can
  regenerate it, because the new secret would act as its owner for somebody else. Held by
  `TestAForgeTokenHasAnOwnerAndDoesNothingElse`.
- **Unknown roles allow nothing.** A role that identity does not know gets `ScopeNone`, which
  allows nothing.
- **A token has an owner.** A token belongs to the user who was shown its secret
  (`tokens.created_by`, from the `Maker` that made or regenerated it). A token made on the host
  belongs to no one. `ActsFor` is the user that a caller acts for, and a token that the caller
  makes gets the same owner.
- **Disabling revokes.** Disabling a user revokes the tokens that they own in the same
  transaction. Held by
  `TestDisablingAUserRevokesTheTokensTheyOwn`.
- **Demotion revokes.** Changing a user's role revokes each owned token that the new role could
  not hold (`mayHold`). For anyone but an admin, such a token is a runner token, or an operator
  token that can do more than the role. Held by
  `TestDemotingAUserRevokesTheTokensTheirRoleCannotHold`.
- **Who starts jobs.** `MayStartJobs` is true only for a user who exists, is not disabled and has
  a role that starts jobs. The schedule asks it before an automation that the user saved starts
  a job.

### People and accounts

- **IDs, not logins.** Identity finds a person by their forge account's ID, never by its login,
  because a login can change hands. The login only caches the name that the account had when
  identity last saw it. Held by `TestSignInKeepsEachPersonsGitHubAccount`.
- **Sign-in records the account.** Signing in finds the person by their github.com account and
  refreshes its login. For a new person, signing in records that account in the transaction that
  makes the person. The new person is the first admin or comes through an invite. Held by
  `TestSignInKeepsEachPersonsGitHubAccount`.
- **One account on each forge.** A person has at most one account on each forge, and an account
  belongs to one person (`ErrAccountTaken`). Linking an account on a forge replaces the one that
  the person had there. Held by `TestAForgeAccountBelongsToOnePerson` and
  `TestAnAdminLinksAndUnlinksAForgeAccount`.
- **The github.com account comes from sign-in.** Only signing in sets the github.com account, so
  linking and unlinking refuse it (`ErrSignInAccount`). Held by
  `TestTheGitHubAccountComesOnlyFromSigningIn`.
- **One admin stays.** A change to a user's role or status keeps at least one active admin
  (`ErrLastAdmin`). Held by
  `TestConcurrentUpdateUserLastAdminPreserved`.
- **Only sign-in adds users.** Only a GitHub sign-in adds a user. `UserByAccount` and
  `UserByEmail` find a user for the proxy in front. An email that two active users hold names
  neither of them (`ErrSeveralUsers`). Held by
  `TestAMemberIsFoundByGitHubIDOrByAnEmailNoOneElseHolds`.
- **Email case.** Identity stores and compares an email with only `A` to `Z` lowered
  (`lowerEmail`). It never uses `strings.ToLower` or SQL's `LOWER`, which fold `İ` into `i` and
  the Kelvin sign into `k`. Those folds would let one address match another. Held by
  `TestAnEmailNamesOnlyTheAddressWithItsLetters`.

### Sign-in

- **One use of a transaction.** Identity consumes an OAuth transaction once, so a replayed
  callback signs nobody in. Held by `TestConcurrentConsumeOAuthTransactionSingleUse`.
- **Rate limit across replicas.** `AllowSignIn` limits each address's attempts to sign in with a
  token bucket in `sign_in_limits`. The bucket is in the database, so the limit holds across
  every replica ([ADR 0018](../../docs/adr/0018-a-stateless-api-tier.md)). Held by
  `TestTheSignInLimitHoldsAcrossProcesses`.
- **IPv6 buckets.** An IPv6 address shares a bucket with its /64, because one subscriber usually
  holds a whole /64. An IPv6 address that carries an IPv4 address, written as IPv6 or by NAT64, counts as
  that IPv4 address. Held by `TestTheSignInLimitCountsAnIPv6AddressByIts64`.

## Tests

- `go test ./internal/identity` (contract, on SQLite, or on PostgreSQL with `TEST_POSTGRES_URL` set)
