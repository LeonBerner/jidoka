package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
)

const (
	// SessionPrefix prefixes opaque random session cookie values.
	SessionPrefix = "mses_"

	// SessionIdleTTL is the sliding idle expiration for browser sessions.
	SessionIdleTTL = 7 * 24 * time.Hour
	// SessionAbsoluteTTL is the hard lifetime cap for browser sessions.
	SessionAbsoluteTTL    = 30 * 24 * time.Hour
	sessionPruneRetention = 30 * 24 * time.Hour

	AuthMethodGitHub = "github"
	AuthMethodToken  = "token"
)

// Session is a browser session persisted in the sessions table.
type Session struct {
	ID            string     `json:"id"`
	AuthMethod    string     `json:"auth_method"`
	UserID        string     `json:"user_id,omitempty"`
	TokenID       string     `json:"token_id,omitempty"`
	UserAgent     string     `json:"user_agent"`
	IPAddress     string     `json:"ip_address"`
	CreatedAt     time.Time  `json:"created_at"`
	LastSeenAt    time.Time  `json:"last_seen_at"`
	IdleExpiresAt time.Time  `json:"idle_expires_at"`
	ExpiresAt     time.Time  `json:"expires_at"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
}

// SessionAuth is the resolved identity of an active browser session.
type SessionAuth struct {
	SessionID   string
	AuthMethod  string
	UserID      string
	TokenID     string
	Name        string
	Role        string
	TokenRole   string
	TokenScope  string
	GitHubLogin string
	Email       string
	DisplayName string
	AvatarURL   string
}

// CreateTokenSession creates a browser session backed by an existing operator token.
// It returns the opaque cookie secret (mses_<64 hex>) once.
func (s *Store) CreateTokenSession(ctx context.Context, tokenID, userAgent, ipAddress string) (string, Session, error) {
	if strings.TrimSpace(tokenID) == "" {
		return "", Session{}, errors.New("token ID is required")
	}
	return s.createSession(ctx, Session{AuthMethod: AuthMethodToken, TokenID: tokenID}, userAgent, ipAddress)
}

// CreateUserSession creates a browser session backed by a human user account.
// It returns the opaque cookie secret (mses_<64 hex>) once.
func (s *Store) CreateUserSession(ctx context.Context, userID, userAgent, ipAddress string) (string, Session, error) {
	if strings.TrimSpace(userID) == "" {
		return "", Session{}, errors.New("user ID is required")
	}
	return s.createSession(ctx, Session{AuthMethod: AuthMethodGitHub, UserID: userID}, userAgent, ipAddress)
}

// createSession stores a session for the owner that session names, and returns
// the cookie secret with the session.
func (s *Store) createSession(ctx context.Context, session Session, userAgent, ipAddress string) (string, Session, error) {
	idHex, err := randomHex(16)
	if err != nil {
		return "", Session{}, err
	}
	secretHex, err := randomHex(32)
	if err != nil {
		return "", Session{}, err
	}
	secret := SessionPrefix + secretHex
	now := s.now().UTC()
	session.ID = "ses_" + idHex
	session.UserAgent = truncateField(userAgent, 512)
	session.IPAddress = truncateField(ipAddress, 128)
	session.CreatedAt = now
	session.LastSeenAt = now
	session.IdleExpiresAt = now.Add(SessionIdleTTL)
	session.ExpiresAt = now.Add(SessionAbsoluteTTL)
	err = s.pool.InsertSession(ctx, sqlitedb.InsertSessionParams{
		ID:            session.ID,
		TokenHash:     hashToken(secret),
		AuthMethod:    session.AuthMethod,
		UserID:        orNull(session.UserID),
		TokenID:       orNull(session.TokenID),
		UserAgent:     session.UserAgent,
		IpAddress:     session.IPAddress,
		CreatedAt:     database.Stamp(now),
		LastSeenAt:    database.Stamp(now),
		IdleExpiresAt: database.Stamp(session.IdleExpiresAt),
		ExpiresAt:     database.Stamp(session.ExpiresAt),
	})
	if err != nil {
		return "", Session{}, err
	}
	return secret, session, nil
}

// AuthenticateSession validates an opaque browser session cookie value, joins
// the owning token or user to enforce live revocation/disabled status and
// roles, and updates last_seen_at/idle_expires_at at most once per minute.
func (s *Store) AuthenticateSession(ctx context.Context, secret string) (SessionAuth, error) {
	if !strings.HasPrefix(secret, SessionPrefix) {
		return SessionAuth{}, ErrNotFound
	}
	now := s.now().UTC()
	nowStamp := database.Stamp(now)
	cutoff := database.Stamp(now.Add(-tokenUseInterval))

	row, err := s.pool.GetLiveSession(ctx, sqlitedb.GetLiveSessionParams{Cutoff: cutoff, Host: GitHubHost, TokenHash: hashToken(secret), Now: nowStamp})
	if err != nil {
		return SessionAuth{}, found(err)
	}
	auth := SessionAuth{SessionID: row.ID, AuthMethod: row.AuthMethod}

	switch auth.AuthMethod {
	case AuthMethodToken:
		if !row.TokenID.Valid || !row.TokenName.Valid || row.TokenRevokedAt.Valid {
			return SessionAuth{}, ErrNotFound
		}
		auth.TokenID = row.TokenID.String
		auth.Name = row.TokenName.String
		auth.TokenRole = row.TokenRole.String
		auth.TokenScope = row.TokenScope.String
		auth.Role = ScopeToUserRole(row.TokenScope.String)
	case AuthMethodGitHub:
		if !row.UserID.Valid || !row.UserRole.Valid || row.UserDisabledAt.Valid {
			return SessionAuth{}, ErrNotFound
		}
		auth.UserID = row.UserID.String
		auth.Role = row.UserRole.String
		auth.GitHubLogin = row.UserLogin.String
		auth.Email = row.UserEmail.String
		auth.DisplayName = row.UserName.String
		auth.AvatarURL = row.UserAvatarUrl.String
		auth.Name = row.UserLogin.String
		if auth.Name == "" {
			auth.Name = row.UserName.String
		}
	default:
		return SessionAuth{}, fmt.Errorf("unknown session auth_method %q", auth.AuthMethod)
	}

	if row.Stale {
		newIdle := now.Add(SessionIdleTTL)
		if absExp := database.ParseTime(orNull(row.ExpiresAt)); absExp != nil && newIdle.After(*absExp) {
			newIdle = *absExp
		}
		err = s.pool.TouchSession(ctx, sqlitedb.TouchSessionParams{Now: nowStamp, IdleExpiresAt: database.Stamp(newIdle), ID: auth.SessionID, Cutoff: cutoff})
		if err != nil {
			return SessionAuth{}, err
		}
	}
	return auth, nil
}

// RevokeSession marks a single session revoked immediately.
func (s *Store) RevokeSession(ctx context.Context, sessionID string) error {
	revoked, err := s.pool.RevokeSession(ctx, sqlitedb.RevokeSessionParams{RevokedAt: orNull(database.Stamp(s.now())), ID: sessionID})
	if err != nil {
		return err
	}
	if revoked == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeSessionForOwner revokes sessionID only if it belongs to the specified
// userID (for GitHub sessions) or tokenID (for token sessions).
func (s *Store) RevokeSessionForOwner(ctx context.Context, sessionID, userID, tokenID string) error {
	var (
		revoked int64
		err     error
	)
	now := orNull(database.Stamp(s.now()))
	switch {
	case userID != "":
		revoked, err = s.pool.RevokeSessionOfUser(ctx, sqlitedb.RevokeSessionOfUserParams{RevokedAt: now, ID: sessionID, UserID: orNull(userID)})
	case tokenID != "":
		revoked, err = s.pool.RevokeSessionOfToken(ctx, sqlitedb.RevokeSessionOfTokenParams{RevokedAt: now, ID: sessionID, TokenID: orNull(tokenID)})
	default:
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if revoked == 0 {
		return ErrNotFound
	}
	return nil
}

// ListActiveSessionsForToken lists active unexpired sessions belonging to tokenID.
func (s *Store) ListActiveSessionsForToken(ctx context.Context, tokenID string) ([]Session, error) {
	rows, err := s.pool.ListLiveSessionsOfToken(ctx, sqlitedb.ListLiveSessionsOfTokenParams{TokenID: orNull(tokenID), Now: database.Stamp(s.now())})
	if err != nil {
		return nil, err
	}
	sessions := make([]Session, 0, len(rows))
	for _, row := range rows {
		// The two list queries select the same columns, so one struct converts to the other.
		sessions = append(sessions, sessionFrom(sqlitedb.ListLiveSessionsOfUserRow(row)))
	}
	return sessions, nil
}

// ListActiveSessionsForUser lists active unexpired sessions belonging to userID.
func (s *Store) ListActiveSessionsForUser(ctx context.Context, userID string) ([]Session, error) {
	rows, err := s.pool.ListLiveSessionsOfUser(ctx, sqlitedb.ListLiveSessionsOfUserParams{UserID: orNull(userID), Now: database.Stamp(s.now())})
	if err != nil {
		return nil, err
	}
	sessions := make([]Session, 0, len(rows))
	for _, row := range rows {
		sessions = append(sessions, sessionFrom(row))
	}
	return sessions, nil
}

func sessionFrom(row sqlitedb.ListLiveSessionsOfUserRow) Session {
	return Session{
		ID:            row.ID,
		AuthMethod:    row.AuthMethod,
		UserID:        row.UserID.String,
		TokenID:       row.TokenID.String,
		UserAgent:     row.UserAgent,
		IPAddress:     row.IpAddress,
		CreatedAt:     parseStamp(row.CreatedAt),
		LastSeenAt:    parseStamp(row.LastSeenAt),
		IdleExpiresAt: parseStamp(row.IdleExpiresAt),
		ExpiresAt:     parseStamp(row.ExpiresAt),
	}
}

// PruneExpiredAuth removes expired OAuth transactions, the sign-in limits that
// are paid off, aged expired/revoked sessions, and expired tokens with their
// sessions.
func (s *Store) PruneExpiredAuth(ctx context.Context) error {
	now := s.now().UTC()
	oldStamp := database.Stamp(now.Add(-sessionPruneRetention))
	if err := s.deleteExpiredTokens(ctx, now); err != nil {
		return err
	}
	if err := s.pool.DeleteOAuthTransactionsExpiredBefore(ctx, database.Stamp(now)); err != nil {
		return err
	}
	if err := s.deletePaidOffSignInLimits(ctx, now); err != nil {
		return err
	}
	return s.pool.DeleteSessionsEndedBefore(ctx, orNull(oldStamp))
}

// deleteExpiredTokens removes the tokens whose expiry has passed, and their
// sessions first, which refer to them.
func (s *Store) deleteExpiredTokens(ctx context.Context, now time.Time) error {
	stamp := orNull(database.Stamp(now))
	return s.inTx(ctx, func(tx transaction) error {
		if err := tx.DeleteSessionsOfExpiredTokens(ctx, stamp); err != nil {
			return err
		}
		return tx.DeleteExpiredTokens(ctx, stamp)
	})
}

func truncateField(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if maxBytes <= 0 {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
