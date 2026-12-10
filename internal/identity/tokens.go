package identity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
)

// ErrTokenExists means an active token already has the name.
var ErrTokenExists = errors.New("an active token with this name exists")

// ErrTokenNameUsed means a revoked token had the name. A name stays with one
// token and the tokens regenerated from it, so a runner's runs never pass to a
// token someone made later under the same name.
var ErrTokenNameUsed = errors.New("a revoked token had this name; choose another name")

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// The roles a token can have. A runner token polls for runs and reports on
// its own. An operator token is for people: the web app, the API and the CLI.
// A token from before roles has RoleAll and can do both.
const (
	RoleAll      = ""
	RoleOperator = "operator"
	RoleRunner   = "runner"
)

// The scopes an operator token can be limited to. ScopeAll (empty) keeps full
// operator access, including sign-in, settings and token management. ScopeRead
// can read jobs, automations and output. ScopeRun can also start and cancel
// jobs. ScopeNone is what a person whose role Jidoka does not know gets: no
// operator action at all. No token can have it.
const (
	ScopeAll  = ""
	ScopeRead = "read"
	ScopeRun  = "run"
	ScopeNone = "none"
)

// Allows reports whether a token with this role may act as want.
func Allows(role, want string) bool { return role == RoleAll || role == want }

// AllowsScope reports whether a token with role and scope may perform an
// operator action requiring wantScope (ScopeAll, ScopeRun or ScopeRead).
func AllowsScope(role, scope, wantScope string) bool {
	if !Allows(role, RoleOperator) {
		return false
	}
	if scope == ScopeAll {
		return true
	}
	switch wantScope {
	case ScopeRead:
		return scope == ScopeRead || scope == ScopeRun
	case ScopeRun:
		return scope == ScopeRun
	default:
		return false
	}
}

// TokenPrefix starts every new API token so a person can recognise it in a
// config file or clipboard. tokenPrefixDisplayLength keeps TokenPrefix plus
// four hex characters (16 bits of the 256-bit secret) so rows can be matched
// to tokens without weakening them.
const (
	TokenPrefix              = "mch_"
	tokenPrefixDisplayLength = len(TokenPrefix) + 4
)

func newToken() (token, prefix string, err error) {
	secret, err := randomHex(32)
	if err != nil {
		return "", "", err
	}
	token = TokenPrefix + secret
	return token, token[:tokenPrefixDisplayLength], nil
}

// Maker is who makes or regenerates a token, and so is shown its secret: a
// user, a token acting for its owner, or neither, on the host.
type Maker struct{ UserID, TokenID string }

// owner is the user a token that maker makes belongs to, or NULL on the host.
// It holds the auth state, so a user cannot be disabled while a token is made
// for them, and refuses a disabled owner.
func (maker Maker) owner(ctx context.Context, tx transaction) (sql.NullString, error) {
	owner := orNull(maker.UserID)
	if maker.TokenID != "" {
		var err error
		if owner, err = tx.GetActiveTokenOwner(ctx, maker.TokenID); err != nil {
			return sql.NullString{}, found(err)
		}
	}
	if !owner.Valid {
		return owner, nil
	}
	if err := tx.LockAuthState(ctx); err != nil {
		return sql.NullString{}, err
	}
	user, err := tx.GetUser(ctx, owner.String)
	if err != nil {
		return sql.NullString{}, found(err)
	}
	if user.DisabledAt.Valid {
		return sql.NullString{}, ErrNotFound
	}
	return owner, nil
}

// ActsFor is the user maker acts for: the user signed in, or the owner of the
// token used. It is empty for a token made on the host, which acts for no one.
func (s *Store) ActsFor(ctx context.Context, maker Maker) (string, error) {
	if maker.TokenID == "" {
		return maker.UserID, nil
	}
	owner, err := s.pool.GetActiveTokenOwner(ctx, maker.TokenID)
	if err != nil {
		return "", found(err)
	}
	return owner.String, nil
}

// CreateToken stores a new token made on the host with a role and full scope,
// returning its only plaintext copy.
func (s *Store) CreateToken(ctx context.Context, name, role string) (string, error) {
	return s.CreateScopedToken(ctx, name, role, ScopeAll, Maker{})
}

// CreateScopedToken stores a new token with a role and optional scope,
// returning its only plaintext copy. The token belongs to maker's user, and
// disabling that user revokes it.
func (s *Store) CreateScopedToken(ctx context.Context, name, role, scope string, maker Maker) (string, error) {
	return s.createToken(ctx, name, role, scope, maker, sql.NullString{})
}

// CreateExpiringToken stores a new full-scope token made on the host with a
// role that stops working once lifetime has passed, returning its only
// plaintext copy. A command that makes a token for itself, such as jidoka
// reload, uses it, so the token ends even when the command cannot delete it.
func (s *Store) CreateExpiringToken(ctx context.Context, name, role string, lifetime time.Duration) (string, error) {
	if lifetime <= 0 {
		return "", errors.New("a token's lifetime must be positive")
	}
	return s.createToken(ctx, name, role, ScopeAll, Maker{}, orNull(database.Stamp(s.now().Add(lifetime))))
}

func (s *Store) createToken(ctx context.Context, name, role, scope string, maker Maker, expiresAt sql.NullString) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("token name is required")
	}
	if strings.Contains(name, "/") {
		return "", errors.New("token name cannot contain /")
	}
	switch role {
	case RoleAll, RoleOperator, RoleRunner:
	default:
		return "", fmt.Errorf("unknown token role %q", role)
	}
	switch scope {
	case ScopeAll, ScopeRead, ScopeRun:
	default:
		return "", fmt.Errorf("unknown token scope %q; must be read or run", scope)
	}
	if scope != ScopeAll && role != RoleOperator {
		return "", fmt.Errorf("scope %q can only be set on an operator token", scope)
	}
	id, err := randomHex(8)
	if err != nil {
		return "", err
	}
	token, prefix, err := newToken()
	if err != nil {
		return "", err
	}
	err = s.inTx(ctx, func(tx transaction) error {
		taken, err := tx.CountActiveTokensNamed(ctx, name)
		if err != nil {
			return err
		}
		if taken > 0 {
			return ErrTokenExists
		}
		used, err := tx.CountTokensNamed(ctx, name)
		if err != nil {
			return err
		}
		if used > 0 {
			return ErrTokenNameUsed
		}
		owner, err := maker.owner(ctx, tx)
		if err != nil {
			return err
		}
		return tx.InsertToken(ctx, sqlitedb.InsertTokenParams{
			ID: id, Name: name, TokenHash: hashToken(token), CreatedAt: database.Stamp(s.now()), Role: role, Prefix: prefix, Scope: scope, ExpiresAt: expiresAt, CreatedBy: owner,
		})
	})
	if err != nil {
		if database.IsUniqueViolation(err) {
			return "", ErrTokenExists
		}
		return "", err
	}
	return token, nil
}

// RegenerateToken atomically revokes an active token and creates a new one
// with the same name, role and scope, returning its only plaintext copy.
func (s *Store) RegenerateToken(ctx context.Context, name string, maker Maker) (string, error) {
	token, _, err := s.RegenerateTokenWithID(ctx, name, maker)
	return token, err
}

// RegenerateTokenWithID atomically revokes an active token (and any browser
// sessions backed by it) and creates a new one with the same name, role and
// scope, returning its plaintext copy and new token ID. The runner that used the
// old token leaves the fleet in the same transaction. The new token belongs to
// maker's user, the one shown its secret.
func (s *Store) RegenerateTokenWithID(ctx context.Context, name string, maker Maker) (string, string, error) {
	id, err := randomHex(8)
	if err != nil {
		return "", "", err
	}
	token, prefix, err := newToken()
	if err != nil {
		return "", "", err
	}
	err = s.inTx(ctx, func(tx transaction) error {
		// The auth state before the token, the order UpdateUser takes them in.
		owner, err := maker.owner(ctx, tx)
		if err != nil {
			return err
		}
		old, err := tx.LockActiveTokenNamed(ctx, name)
		if err != nil {
			return found(err)
		}
		now := database.Stamp(s.now())
		if err := s.revoke(ctx, tx, old.ID, name, now); err != nil {
			return err
		}
		return tx.InsertToken(ctx, sqlitedb.InsertTokenParams{
			ID: id, Name: name, TokenHash: hashToken(token), CreatedAt: now, Role: old.Role, Prefix: prefix, Scope: old.Scope, ExpiresAt: old.ExpiresAt, CreatedBy: owner,
		})
	})
	if err != nil {
		return "", "", err
	}
	return token, id, nil
}

// TokenInfo describes a token without revealing it.
type TokenInfo struct {
	Name       string
	Role       string
	Scope      string
	Prefix     string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

// ListTokens returns every token, oldest first.
func (s *Store) ListTokens(ctx context.Context) ([]TokenInfo, error) {
	rows, err := s.pool.ListTokens(ctx)
	if err != nil {
		return nil, err
	}
	tokens := make([]TokenInfo, 0, len(rows))
	for _, row := range rows {
		tokens = append(tokens, TokenInfo{
			Name:       row.Name,
			Role:       row.Role,
			Scope:      row.Scope,
			Prefix:     row.Prefix,
			CreatedAt:  parseStamp(row.CreatedAt),
			LastUsedAt: database.ParseTime(row.LastUsedAt),
			RevokedAt:  database.ParseTime(row.RevokedAt),
		})
	}
	return tokens, nil
}

// RevokeToken ends an active token. Its sign-ins end with it, and a runner
// that used it leaves the fleet, all in one transaction.
func (s *Store) RevokeToken(ctx context.Context, name string) error {
	return s.inTx(ctx, func(tx transaction) error {
		token, err := tx.LockActiveTokenNamed(ctx, name)
		if err != nil {
			return found(err)
		}
		return s.revoke(ctx, tx, token.ID, name, database.Stamp(s.now()))
	})
}

// revoke ends the active token id, named name, inside tx: its sign-ins end
// with it, and a runner that used it leaves the fleet.
func (s *Store) revoke(ctx context.Context, tx transaction, id, name, now string) error {
	if err := tx.RevokeToken(ctx, sqlitedb.RevokeTokenParams{RevokedAt: orNull(now), ID: id}); err != nil {
		return err
	}
	if err := tx.RevokeSessionsOfToken(ctx, sqlitedb.RevokeSessionsOfTokenParams{RevokedAt: orNull(now), TokenID: orNull(id)}); err != nil {
		return err
	}
	return s.runners.ForgetRunner(ctx, tx.raw, name)
}

// DeleteToken removes a token record completely. Short-lived CLI commands such
// as jidoka reload use it to clean up one-shot tokens without cluttering
// jidoka token list.
func (s *Store) DeleteToken(ctx context.Context, name string) error {
	return s.inTx(ctx, func(tx transaction) error {
		if err := tx.DeleteSessionsOfTokenNamed(ctx, name); err != nil {
			return err
		}
		return tx.DeleteTokensNamed(ctx, name)
	})
}

// HasActiveRoleAllToken reports whether any active pre-role (RoleAll) token exists.
func (s *Store) HasActiveRoleAllToken(ctx context.Context) (bool, error) {
	return s.pool.AnyActiveTokenWithRole(ctx, RoleAll)
}

// tokenUseInterval is how stale last_used_at may get before a request
// records a new use. Every authenticated request calls Authenticate, so writing
// each time would turn the web UI's polling and runner heartbeats into
// writes that compete with run event ingestion.
const tokenUseInterval = time.Minute

// TokenAuth is the identity and permissions of an authenticated token.
type TokenAuth struct {
	ID    string
	Name  string
	Role  string
	Scope string
}

// Authenticate returns the ID, name, role and scope of a valid token and
// records its use, at most once per tokenUseInterval. A revoked or expired
// token is ErrNotFound.
func (s *Store) Authenticate(ctx context.Context, token string) (TokenAuth, error) {
	now := s.now()
	hash := hashToken(token)
	cutoff := database.Stamp(now.Add(-tokenUseInterval))
	row, err := s.pool.GetTokenBySecretHash(ctx, sqlitedb.GetTokenBySecretHashParams{Cutoff: orNull(cutoff), TokenHash: hash, Now: orNull(database.Stamp(now))})
	if err != nil {
		return TokenAuth{}, found(err)
	}
	auth := TokenAuth{ID: row.ID, Name: row.Name, Role: row.Role, Scope: row.Scope}
	if !row.Stale {
		return auth, nil
	}
	err = s.pool.TouchToken(ctx, sqlitedb.TouchTokenParams{Now: orNull(database.Stamp(now)), TokenHash: hash, Cutoff: orNull(cutoff)})
	return auth, err
}

// TokenName returns the name and role of a valid token and records its use,
// at most once per tokenUseInterval.
func (s *Store) TokenName(ctx context.Context, token string) (name, role string, err error) {
	auth, err := s.Authenticate(ctx, token)
	return auth.Name, auth.Role, err
}
