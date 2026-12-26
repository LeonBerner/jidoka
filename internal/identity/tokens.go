package identity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/identity/internal/sqlitedb"
)

var ErrTokenExists = errors.New("an active token with this name exists")

// A name stays with one token and the tokens regenerated from it. So a runner's
// runs never pass to a later token with the same name.
// ErrForgeTokenKept is why nobody regenerates a forge token: the new secret would act as its owner for somebody else.
var ErrForgeTokenKept = errors.New("nobody can regenerate a forge access token, because it acts as its owner; revoke it, and make a new one on the host with tsune token create")

var ErrTokenNameUsed = errors.New("a revoked token had this name; choose another name")

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

const (
	RoleOperator = "operator"
	RoleRunner   = "runner"
	RoleForge    = "forge"
)

// ScopeAll is empty. ScopeNone allows no operator action, and no token can have
// it.
const (
	ScopeAll  = ""
	ScopeRead = "read"
	ScopeRun  = "run"
	ScopeNone = "none"
)

func Allows(role, want string) bool {
	return role == want
}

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

// tokenPrefixDisplayLength keeps 16 bits of the 256-bit secret, so a row can be
// matched to a token without weakening it.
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

type Maker struct{ UserID, TokenID string }

// owner holds the auth state, so a user cannot be disabled while a token is made
// for them.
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

func (s *Store) CreateToken(ctx context.Context, name, role string) (string, error) {
	return s.CreateScopedToken(ctx, name, role, ScopeAll, Maker{})
}

func (s *Store) CreateScopedToken(ctx context.Context, name, role, scope string, maker Maker) (string, error) {
	return s.createToken(ctx, newTokenRow{name: name, role: role, scope: scope, maker: maker})
}

// CreateForgeToken makes a token that can only read the repositories in read, and only while its owner may read them.
func (s *Store) CreateForgeToken(ctx context.Context, name string, read []string, ownerID string) (string, error) {
	return s.createToken(ctx, newTokenRow{name: name, role: RoleForge, forgeRead: read, maker: Maker{UserID: ownerID}})
}

func (s *Store) CreateExpiringToken(ctx context.Context, name, role string, lifetime time.Duration) (string, error) {
	if lifetime <= 0 {
		return "", errors.New("a token's lifetime must be positive")
	}
	return s.createToken(ctx, newTokenRow{name: name, role: role, expiresAt: orNull(database.Stamp(s.now().Add(lifetime)))})
}

type newTokenRow struct {
	name, role, scope string
	forgeRead         []string
	maker             Maker
	expiresAt         sql.NullString
}

func (s *Store) createToken(ctx context.Context, row newTokenRow) (string, error) {
	name, role, scope := strings.TrimSpace(row.name), row.role, row.scope
	if name == "" {
		return "", errors.New("token name is required")
	}
	if strings.Contains(name, "/") {
		return "", errors.New("token name cannot contain /")
	}
	switch role {
	case RoleOperator, RoleRunner, RoleForge:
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
	if (role == RoleForge) != (len(row.forgeRead) > 0) {
		return "", errors.New("a forge token needs the repositories that it can read, and no other token has them")
	}
	if role == RoleForge && row.maker.UserID == "" {
		return "", errors.New("a forge token needs an owner")
	}
	if slices.ContainsFunc(row.forgeRead, func(repo string) bool { return repo == "" || strings.ContainsFunc(repo, unicode.IsSpace) }) {
		return "", errors.New("a repository name cannot be empty or have a space")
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
		owner, err := row.maker.owner(ctx, tx)
		if err != nil {
			return err
		}
		return tx.InsertToken(ctx, sqlitedb.InsertTokenParams{
			ID: id, Name: name, TokenHash: hashToken(token), CreatedAt: database.Stamp(s.now()), Role: role, Prefix: prefix, Scope: scope, ForgeRead: strings.Join(row.forgeRead, " "), ExpiresAt: row.expiresAt, CreatedBy: owner,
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

// CreateNumberedToken gives the token the name base, or the first free one of base-2, base-3 and so on.
func (s *Store) CreateNumberedToken(ctx context.Context, base, role string) (name, secret string, err error) {
	name = base
	for next := 2; ; next++ {
		secret, err = s.CreateToken(ctx, name, role)
		if !errors.Is(err, ErrTokenNameUsed) && !errors.Is(err, ErrTokenExists) {
			return name, secret, err
		}
		name = fmt.Sprintf("%s-%d", base, next)
	}
}

func (s *Store) RegenerateToken(ctx context.Context, name string, maker Maker) (string, error) {
	token, _, err := s.RegenerateTokenWithID(ctx, name, maker)
	return token, err
}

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
		if old.Role == RoleForge {
			return ErrForgeTokenKept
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

type TokenInfo struct {
	Name       string
	Role       string
	Scope      string
	ForgeRead  []string
	OwnerID    string
	Prefix     string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
	ExpiresAt  *time.Time
}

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
			ForgeRead:  strings.Fields(row.ForgeRead),
			OwnerID:    row.CreatedBy.String,
			Prefix:     row.Prefix,
			CreatedAt:  parseStamp(row.CreatedAt),
			LastUsedAt: database.ParseTime(row.LastUsedAt),
			RevokedAt:  database.ParseTime(row.RevokedAt),
			ExpiresAt:  database.ParseTime(row.ExpiresAt),
		})
	}
	return tokens, nil
}

func (s *Store) RevokeToken(ctx context.Context, name string) error {
	return s.inTx(ctx, func(tx transaction) error {
		token, err := tx.LockActiveTokenNamed(ctx, name)
		if err != nil {
			return found(err)
		}
		return s.revoke(ctx, tx, token.ID, name, database.Stamp(s.now()))
	})
}

func (s *Store) revoke(ctx context.Context, tx transaction, id, name, now string) error {
	if err := tx.RevokeToken(ctx, sqlitedb.RevokeTokenParams{RevokedAt: orNull(now), ID: id}); err != nil {
		return err
	}
	if err := tx.RevokeSessionsOfToken(ctx, sqlitedb.RevokeSessionsOfTokenParams{RevokedAt: orNull(now), TokenID: orNull(id)}); err != nil {
		return err
	}
	return s.runners.ForgetRunner(ctx, tx.raw, name)
}

func (s *Store) DeleteToken(ctx context.Context, name string) error {
	return s.inTx(ctx, func(tx transaction) error {
		if err := tx.DeleteSessionsOfTokenNamed(ctx, name); err != nil {
			return err
		}
		return tx.DeleteTokensNamed(ctx, name)
	})
}

// A write on each request would make polling and heartbeats compete with event
// ingestion.
const tokenUseInterval = time.Minute

type TokenAuth struct {
	ID        string
	Name      string
	Role      string
	Scope     string
	ForgeRead []string
}

func (s *Store) Authenticate(ctx context.Context, token string) (TokenAuth, error) {
	now := s.now()
	hash := hashToken(token)
	cutoff := database.Stamp(now.Add(-tokenUseInterval))
	row, err := s.pool.GetTokenBySecretHash(ctx, sqlitedb.GetTokenBySecretHashParams{Cutoff: orNull(cutoff), TokenHash: hash, Now: orNull(database.Stamp(now))})
	if err != nil {
		return TokenAuth{}, found(err)
	}
	auth := TokenAuth{ID: row.ID, Name: row.Name, Role: row.Role, Scope: row.Scope, ForgeRead: strings.Fields(row.ForgeRead)}
	if !row.Stale {
		return auth, nil
	}
	err = s.pool.TouchToken(ctx, sqlitedb.TouchTokenParams{Now: orNull(database.Stamp(now)), TokenHash: hash, Cutoff: orNull(cutoff)})
	return auth, err
}
