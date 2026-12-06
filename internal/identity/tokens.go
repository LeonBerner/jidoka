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
)

// ErrTokenExists means an active token already has the name.
var ErrTokenExists = errors.New("an active token with this name exists")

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
// jobs.
const (
	ScopeAll  = ""
	ScopeRead = "read"
	ScopeRun  = "run"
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

// CreateToken stores a new token with a role and full scope, returning its
// only plaintext copy.
func (s *Store) CreateToken(ctx context.Context, name, role string) (string, error) {
	return s.CreateScopedToken(ctx, name, role, ScopeAll)
}

// CreateScopedToken stores a new token with a role and optional scope,
// returning its only plaintext copy.
func (s *Store) CreateScopedToken(ctx context.Context, name, role, scope string) (string, error) {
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
	err = s.inTx(ctx, func(tx querier) error {
		var taken int
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tokens WHERE name=? AND revoked_at IS NULL`, name).Scan(&taken)
		if err != nil {
			return err
		}
		if taken > 0 {
			return ErrTokenExists
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO tokens(id,name,token_hash,created_at,role,prefix,scope) VALUES(?,?,?,?,?,?,?)`, id, name, hashToken(token), database.Stamp(s.now()), role, prefix, scope)
		return err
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
func (s *Store) RegenerateToken(ctx context.Context, name string) (string, error) {
	token, _, err := s.RegenerateTokenWithID(ctx, name)
	return token, err
}

// RegenerateTokenWithID atomically revokes an active token (and any browser
// sessions backed by it) and creates a new one with the same name, role and
// scope, returning its plaintext copy and new token ID. The runner that used the
// old token leaves the fleet in the same transaction.
func (s *Store) RegenerateTokenWithID(ctx context.Context, name string) (string, string, error) {
	id, err := randomHex(8)
	if err != nil {
		return "", "", err
	}
	token, prefix, err := newToken()
	if err != nil {
		return "", "", err
	}
	err = s.inTx(ctx, func(tx querier) error {
		var oldID, role, scope string
		err := tx.QueryRowContext(ctx, `SELECT id,role,scope FROM tokens WHERE name=? AND revoked_at IS NULL`+s.forUpdate(), name).Scan(&oldID, &role, &scope)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := database.Stamp(s.now())
		if _, err := tx.ExecContext(ctx, `UPDATE tokens SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, now, oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE token_id=? AND revoked_at IS NULL`, now, oldID); err != nil {
			return err
		}
		if err := s.runners.ForgetRunner(ctx, tx, name); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO tokens(id,name,token_hash,created_at,role,prefix,scope) VALUES(?,?,?,?,?,?,?)`, id, name, hashToken(token), now, role, prefix, scope)
		return err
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
	rows, err := s.q().QueryContext(ctx, `SELECT name,role,scope,prefix,created_at,last_used_at,revoked_at FROM tokens ORDER BY created_at,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tokens := []TokenInfo{}
	for rows.Next() {
		var info TokenInfo
		var created string
		var used, revoked sql.NullString
		if err := rows.Scan(&info.Name, &info.Role, &info.Scope, &info.Prefix, &created, &used, &revoked); err != nil {
			return nil, err
		}
		info.CreatedAt = *database.ParseTime(sql.NullString{String: created, Valid: true})
		info.LastUsedAt, info.RevokedAt = database.ParseTime(used), database.ParseTime(revoked)
		tokens = append(tokens, info)
	}
	return tokens, rows.Err()
}

// RevokeToken ends an active token. Its sign-ins end with it, and a runner
// that used it leaves the fleet, all in one transaction.
func (s *Store) RevokeToken(ctx context.Context, name string) error {
	return s.inTx(ctx, func(tx querier) error {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT id FROM tokens WHERE name=? AND revoked_at IS NULL`+s.forUpdate(), name).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := database.Stamp(s.now())
		if _, err := tx.ExecContext(ctx, `UPDATE tokens SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, now, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE token_id=? AND revoked_at IS NULL`, now, id); err != nil {
			return err
		}
		return s.runners.ForgetRunner(ctx, tx, name)
	})
}

// DeleteToken removes a token record completely. Short-lived CLI commands such
// as jidoka reload use it to clean up one-shot tokens without cluttering
// jidoka token list.
func (s *Store) DeleteToken(ctx context.Context, name string) error {
	return s.inTx(ctx, func(tx querier) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE token_id IN (SELECT id FROM tokens WHERE name=?)`, name); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM tokens WHERE name=?`, name)
		return err
	})
}

// HasActiveRoleAllToken reports whether any active pre-role (RoleAll) token exists.
func (s *Store) HasActiveRoleAllToken(ctx context.Context) (bool, error) {
	var found bool
	err := s.q().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tokens WHERE role=? AND revoked_at IS NULL)`, RoleAll).Scan(&found)
	return found, err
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
// records its use, at most once per tokenUseInterval.
func (s *Store) Authenticate(ctx context.Context, token string) (TokenAuth, error) {
	now := s.now()
	hash := hashToken(token)
	// Stamps are fixed-width UTC, so they compare as strings.
	cutoff := database.Stamp(now.Add(-tokenUseInterval))
	var auth TokenAuth
	var stale bool
	err := s.q().QueryRowContext(ctx, `SELECT id,name,role,scope,(last_used_at IS NULL OR last_used_at<?) FROM tokens WHERE token_hash=? AND revoked_at IS NULL`, cutoff, hash).Scan(&auth.ID, &auth.Name, &auth.Role, &auth.Scope, &stale)
	if errors.Is(err, sql.ErrNoRows) {
		return TokenAuth{}, ErrNotFound
	}
	if err != nil || !stale {
		return auth, err
	}
	// The guard repeats the staleness check so that concurrent requests
	// write once between them.
	_, err = s.q().ExecContext(ctx, `UPDATE tokens SET last_used_at=? WHERE token_hash=? AND revoked_at IS NULL AND (last_used_at IS NULL OR last_used_at<?)`, database.Stamp(now), hash, cutoff)
	return auth, err
}

// TokenName returns the name and role of a valid token and records its use,
// at most once per tokenUseInterval.
func (s *Store) TokenName(ctx context.Context, token string) (name, role string, err error) {
	auth, err := s.Authenticate(ctx, token)
	return auth.Name, auth.Role, err
}
