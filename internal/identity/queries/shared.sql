-- name: LockAuthState :exec
-- Serializes the transaction against every other one that provisions users or
-- invites, by writing the singleton row.
UPDATE auth_state SET id = id WHERE id = 1;

-- name: GetBootstrappedAt :one
SELECT bootstrapped_at FROM auth_state WHERE id = 1;

-- name: MarkBootstrapped :exec
UPDATE auth_state SET bootstrapped_at = sqlc.arg(bootstrapped_at) WHERE id = 1 AND bootstrapped_at IS NULL;

-- name: ListUsers :many
-- Active users first, then oldest first, each with their latest session activity.
-- last_seen_at is empty for a user who never signed in.
SELECT
    sqlc.embed(u),
    CAST(COALESCE((SELECT MAX(s.last_seen_at) FROM sessions s WHERE s.user_id = u.id), '') AS TEXT) AS last_seen_at
FROM users u
ORDER BY CASE WHEN u.disabled_at IS NULL THEN 0 ELSE 1 END ASC, u.created_at ASC, u.id ASC;

-- name: GetUser :one
SELECT id, role, email, name, avatar_url, invited_by, disabled_at, created_at, updated_at
FROM users WHERE id = sqlc.arg(id);

-- name: GetUserByIDOrLogin :one
-- The user with the ID, or the one whose account on host has the login now.
SELECT id, role, email, name, avatar_url, invited_by, disabled_at, created_at, updated_at
FROM users
WHERE id = sqlc.arg(key)
   OR id IN (SELECT user_id FROM forge_accounts WHERE host = sqlc.arg(host) AND LOWER(login) = LOWER(sqlc.arg(key)))
LIMIT 1;

-- name: ListUsersByEmail :many
-- Active users first. An email is stored as lowerEmail lowered it and compared
-- exactly, since LOWER folds some letters outside ASCII into ASCII ones in
-- PostgreSQL's locales.
SELECT id, role, email, name, avatar_url, invited_by, disabled_at, created_at, updated_at
FROM users WHERE email = sqlc.arg(email)
ORDER BY disabled_at IS NOT NULL LIMIT 2;

-- name: CountActiveUsersWithRole :one
SELECT COUNT(*) FROM users WHERE role = sqlc.arg(role) AND disabled_at IS NULL;

-- name: CountUsersByEmail :one
SELECT COUNT(*) FROM users WHERE email = sqlc.arg(email);

-- name: InsertUser :exec
INSERT INTO users(id, role, email, name, avatar_url, invited_by, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(role), sqlc.arg(email), sqlc.arg(name), sqlc.arg(avatar_url), sqlc.arg(invited_by),
        sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: GetAccountHolder :one
-- The user whose account on host has the ID.
SELECT user_id FROM forge_accounts WHERE host = sqlc.arg(host) AND account_id = sqlc.arg(account_id);

-- name: ListForgeAccounts :many
SELECT user_id, host, account_id, login FROM forge_accounts;

-- name: ListForgeAccountsOfUser :many
SELECT user_id, host, account_id, login FROM forge_accounts WHERE user_id = sqlc.arg(user_id);

-- name: PutForgeAccount :exec
-- Sets the user's account on host, in place of any they had there.
INSERT INTO forge_accounts(user_id, host, account_id, login)
VALUES (sqlc.arg(user_id), sqlc.arg(host), sqlc.arg(account_id), sqlc.arg(login))
ON CONFLICT (user_id, host) DO UPDATE SET account_id = excluded.account_id, login = excluded.login;

-- name: DeleteForgeAccount :execrows
DELETE FROM forge_accounts WHERE user_id = sqlc.arg(user_id) AND host = sqlc.arg(host);

-- name: SetUserAccess :exec
UPDATE users
SET role = sqlc.arg(role), disabled_at = sqlc.arg(disabled_at), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: RefreshUserProfile :exec
UPDATE users
SET email = sqlc.arg(email), name = sqlc.arg(name), avatar_url = sqlc.arg(avatar_url), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: InsertInvite :exec
INSERT INTO invites(id, role, github_id, github_login, email, token_hash, created_by, expires_at, created_at)
VALUES (sqlc.arg(id), sqlc.arg(role), sqlc.arg(github_id), sqlc.arg(github_login), sqlc.arg(email), sqlc.arg(token_hash),
        sqlc.arg(created_by), sqlc.arg(expires_at), sqlc.arg(created_at));

-- name: ListPendingInvites :many
SELECT id, role, github_id, github_login, email, created_by, expires_at, created_at
FROM invites
WHERE accepted_at IS NULL AND revoked_at IS NULL AND expires_at > sqlc.arg(now)
ORDER BY created_at DESC, id DESC;

-- name: GetOpenInvite :one
SELECT id, role, github_id, github_login, email, created_by
FROM invites
WHERE id = sqlc.arg(id) AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > sqlc.arg(now);

-- name: GetInviteBySecretHash :one
SELECT id, role, github_id, github_login, email, created_by, expires_at, created_at
FROM invites
WHERE token_hash = sqlc.arg(token_hash) AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > sqlc.arg(now);

-- name: GetUnansweredInvite :one
-- An invite nobody has accepted or revoked, expired or not.
SELECT id, role, github_id, github_login, email, created_by, created_at
FROM invites
WHERE id = sqlc.arg(id) AND accepted_at IS NULL AND revoked_at IS NULL;

-- name: RotateInviteSecret :exec
UPDATE invites SET token_hash = sqlc.arg(token_hash), expires_at = sqlc.arg(expires_at) WHERE id = sqlc.arg(id);

-- name: AcceptInvite :exec
UPDATE invites SET accepted_by = sqlc.arg(accepted_by), accepted_at = sqlc.arg(accepted_at) WHERE id = sqlc.arg(id);

-- name: RevokeInvite :execrows
UPDATE invites SET revoked_at = sqlc.arg(revoked_at)
WHERE id = sqlc.arg(id) AND accepted_at IS NULL AND revoked_at IS NULL;

-- name: RevokeInvitesForGitHubID :exec
UPDATE invites SET revoked_at = sqlc.arg(revoked_at)
WHERE github_id = sqlc.arg(github_id) AND accepted_at IS NULL AND revoked_at IS NULL;

-- name: RevokeInvitesForEmail :exec
UPDATE invites SET revoked_at = sqlc.arg(revoked_at)
WHERE email = sqlc.arg(email) AND accepted_at IS NULL AND revoked_at IS NULL;

-- name: InsertSession :exec
INSERT INTO sessions(id, token_hash, auth_method, user_id, token_id, user_agent, ip_address,
                     created_at, last_seen_at, idle_expires_at, expires_at)
VALUES (sqlc.arg(id), sqlc.arg(token_hash), sqlc.arg(auth_method), sqlc.arg(user_id), sqlc.arg(token_id),
        sqlc.arg(user_agent), sqlc.arg(ip_address), sqlc.arg(created_at), sqlc.arg(last_seen_at),
        sqlc.arg(idle_expires_at), sqlc.arg(expires_at));

-- name: GetLiveSession :one
-- A session that is neither revoked nor expired, with the token or user behind it, and
-- the user's login on host. stale says last_seen_at is older than cutoff, so the caller
-- should refresh it.
SELECT
    s.id, s.auth_method, s.user_id, s.token_id, s.expires_at,
    CAST((s.last_seen_at < sqlc.arg(cutoff)) AS BOOLEAN) AS stale,
    t.name AS token_name, t.role AS token_role, t.scope AS token_scope, t.revoked_at AS token_revoked_at,
    u.role AS user_role, a.login AS user_login, u.email AS user_email,
    u.name AS user_name, u.avatar_url AS user_avatar_url, u.disabled_at AS user_disabled_at
FROM sessions s
LEFT JOIN tokens t ON s.token_id = t.id
LEFT JOIN users u ON s.user_id = u.id
LEFT JOIN forge_accounts a ON a.user_id = u.id AND a.host = sqlc.arg(host)
WHERE s.token_hash = sqlc.arg(token_hash)
  AND s.revoked_at IS NULL
  AND s.idle_expires_at > sqlc.arg(now)
  AND s.expires_at > sqlc.arg(now)
  AND (t.expires_at IS NULL OR t.expires_at > sqlc.arg(now));

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = sqlc.arg(now), idle_expires_at = sqlc.arg(idle_expires_at)
WHERE id = sqlc.arg(id) AND revoked_at IS NULL AND last_seen_at < sqlc.arg(cutoff);

-- name: RevokeSession :execrows
UPDATE sessions SET revoked_at = sqlc.arg(revoked_at) WHERE id = sqlc.arg(id) AND revoked_at IS NULL;

-- name: RevokeSessionOfUser :execrows
UPDATE sessions SET revoked_at = sqlc.arg(revoked_at)
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND revoked_at IS NULL;

-- name: RevokeSessionOfToken :execrows
UPDATE sessions SET revoked_at = sqlc.arg(revoked_at)
WHERE id = sqlc.arg(id) AND token_id = sqlc.arg(token_id) AND revoked_at IS NULL;

-- name: RevokeSessionsOfUser :exec
UPDATE sessions SET revoked_at = sqlc.arg(revoked_at) WHERE user_id = sqlc.arg(user_id) AND revoked_at IS NULL;

-- name: RevokeSessionsOfToken :exec
UPDATE sessions SET revoked_at = sqlc.arg(revoked_at) WHERE token_id = sqlc.arg(token_id) AND revoked_at IS NULL;

-- name: ListLiveSessionsOfToken :many
SELECT id, auth_method, user_id, token_id, user_agent, ip_address, created_at, last_seen_at, idle_expires_at, expires_at
FROM sessions
WHERE token_id = sqlc.arg(token_id) AND revoked_at IS NULL AND idle_expires_at > sqlc.arg(now) AND expires_at > sqlc.arg(now)
ORDER BY last_seen_at DESC, id DESC;

-- name: ListLiveSessionsOfUser :many
SELECT id, auth_method, user_id, token_id, user_agent, ip_address, created_at, last_seen_at, idle_expires_at, expires_at
FROM sessions
WHERE user_id = sqlc.arg(user_id) AND revoked_at IS NULL AND idle_expires_at > sqlc.arg(now) AND expires_at > sqlc.arg(now)
ORDER BY last_seen_at DESC, id DESC;

-- name: DeleteSessionsOfTokenNamed :exec
DELETE FROM sessions WHERE token_id IN (SELECT id FROM tokens WHERE name = sqlc.arg(name));

-- name: DeleteSessionsEndedBefore :exec
DELETE FROM sessions
WHERE (revoked_at IS NOT NULL AND revoked_at < sqlc.arg(cutoff)) OR expires_at < sqlc.arg(cutoff);

-- name: InsertOAuthTransaction :exec
INSERT INTO oauth_transactions(id_hash, provider, state, pkce_verifier, return_to, invite_id, expires_at, created_at)
VALUES (sqlc.arg(id_hash), sqlc.arg(provider), sqlc.arg(state), sqlc.arg(pkce_verifier), sqlc.arg(return_to),
        sqlc.arg(invite_id), sqlc.arg(expires_at), sqlc.arg(created_at));

-- name: TakeOAuthTransaction :one
-- Reads and deletes in one statement, so a callback cannot be replayed.
DELETE FROM oauth_transactions
WHERE id_hash = sqlc.arg(id_hash) AND expires_at > sqlc.arg(now)
RETURNING provider, state, pkce_verifier, return_to, invite_id, expires_at, created_at;

-- name: DeleteOAuthTransactionsExpiredBefore :exec
DELETE FROM oauth_transactions WHERE expires_at < sqlc.arg(now);

-- name: InsertToken :exec
INSERT INTO tokens(id, name, token_hash, created_at, role, prefix, scope, expires_at, created_by)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(token_hash), sqlc.arg(created_at), sqlc.arg(role), sqlc.arg(prefix), sqlc.arg(scope), sqlc.narg(expires_at), sqlc.arg(created_by));

-- name: GetActiveTokenOwner :one
SELECT created_by FROM tokens WHERE id = sqlc.arg(id) AND revoked_at IS NULL;

-- name: ListActiveTokensOwnedBy :many
SELECT id, name, role, scope FROM tokens WHERE created_by = sqlc.arg(created_by) AND revoked_at IS NULL ORDER BY created_at, id;

-- name: CountActiveTokensNamed :one
SELECT COUNT(*) FROM tokens WHERE name = sqlc.arg(name) AND revoked_at IS NULL;

-- name: CountTokensNamed :one
-- Counts revoked tokens too: a name is never given to a new token twice.
SELECT COUNT(*) FROM tokens WHERE name = sqlc.arg(name);

-- name: RevokeToken :exec
UPDATE tokens SET revoked_at = sqlc.arg(revoked_at) WHERE id = sqlc.arg(id) AND revoked_at IS NULL;

-- name: ListTokens :many
SELECT name, role, scope, prefix, created_at, last_used_at, revoked_at FROM tokens ORDER BY created_at, id;

-- name: DeleteTokensNamed :exec
DELETE FROM tokens WHERE name = sqlc.arg(name);

-- name: AnyActiveTokenWithRole :one
SELECT EXISTS(SELECT 1 FROM tokens WHERE role = sqlc.arg(role) AND revoked_at IS NULL);

-- name: GetTokenBySecretHash :one
-- stale says the token has not been used since cutoff, so the caller should record this use.
SELECT id, name, role, scope, CAST((last_used_at IS NULL OR last_used_at < sqlc.arg(cutoff)) AS BOOLEAN) AS stale
FROM tokens WHERE token_hash = sqlc.arg(token_hash) AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > sqlc.arg(now));

-- name: DeleteSessionsOfExpiredTokens :exec
DELETE FROM sessions WHERE token_id IN (SELECT t.id FROM tokens t WHERE t.expires_at <= sqlc.arg(now));

-- name: DeleteExpiredTokens :exec
DELETE FROM tokens WHERE expires_at <= sqlc.arg(now);

-- name: TouchToken :exec
UPDATE tokens SET last_used_at = sqlc.arg(now)
WHERE token_hash = sqlc.arg(token_hash) AND revoked_at IS NULL AND (last_used_at IS NULL OR last_used_at < sqlc.arg(cutoff));

-- name: CreateSignInLimit :exec
-- Creates a client's bucket paid off, unless it has one. sqlc does not rewrite a named argument
-- in an ON CONFLICT clause on SQLite, so TakeSignInAttempt is an UPDATE of its own.
INSERT INTO sign_in_limits(client, paid_off_at, allowed) VALUES(sqlc.arg(client), 0, 1)
ON CONFLICT(client) DO NOTHING;

-- name: TakeSignInAttempt :one
-- Takes an attempt to sign in from a client's bucket and returns whether there was one to take.
-- An attempt is within the limit when the bucket is paid off by latest. It then costs one
-- interval, counted from now or from when the bucket is paid off, whichever is later. An attempt
-- over the limit costs nothing.
UPDATE sign_in_limits SET
  allowed = CASE WHEN paid_off_at <= sqlc.arg(latest) THEN 1 ELSE 0 END,
  paid_off_at = CASE
    WHEN paid_off_at > sqlc.arg(latest) THEN paid_off_at
    WHEN paid_off_at > sqlc.arg(now) THEN paid_off_at + sqlc.arg(interval)
    ELSE sqlc.arg(now) + sqlc.arg(interval) END
WHERE client = sqlc.arg(client)
RETURNING allowed;

-- name: DeleteSignInLimitsPaidOffBy :exec
DELETE FROM sign_in_limits WHERE paid_off_at <= sqlc.arg(now);
