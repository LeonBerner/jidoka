package identity

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
)

const (
	// OAuthCookiePrefix prefixes opaque random OAuth transaction cookie values.
	OAuthCookiePrefix = "moauth_"

	// OAuthTransactionTTL is how long an OAuth login handshake remains valid.
	OAuthTransactionTTL = 10 * time.Minute
)

// OAuthTransaction stores server-side state for an in-flight OAuth handshake.
type OAuthTransaction struct {
	Provider     string
	State        string
	PKCEVerifier string
	ReturnTo     string
	InviteID     string
	ExpiresAt    time.Time
	CreatedAt    time.Time
}

// CreateOAuthTransaction persists a short-lived server-side OAuth handshake
// state and returns the opaque cookie secret (moauth_<64 hex>).
func (s *Store) CreateOAuthTransaction(ctx context.Context, provider, state, pkceVerifier, returnTo, inviteID string) (string, error) {
	secretHex, err := randomHex(32)
	if err != nil {
		return "", err
	}
	secret := OAuthCookiePrefix + secretHex
	now := s.now().UTC()
	exp := now.Add(OAuthTransactionTTL)
	if returnTo == "" {
		returnTo = "/"
	}
	var inviteArg any
	if inviteID != "" {
		inviteArg = inviteID
	}
	_, err = s.q().ExecContext(ctx, `
		INSERT INTO oauth_transactions(id_hash, provider, state, pkce_verifier, return_to, invite_id, expires_at, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		hashToken(secret), provider, state, pkceVerifier, returnTo, inviteArg, database.Stamp(exp), database.Stamp(now),
	)
	if err != nil {
		return "", err
	}
	return secret, nil
}

// ConsumeOAuthTransaction atomically reads and deletes an unexpired OAuth
// transaction by its cookie secret, preventing callback replay.
func (s *Store) ConsumeOAuthTransaction(ctx context.Context, secret string) (OAuthTransaction, error) {
	if !strings.HasPrefix(secret, OAuthCookiePrefix) {
		return OAuthTransaction{}, ErrNotFound
	}
	hash := hashToken(secret)
	nowStamp := database.Stamp(s.now().UTC())
	var (
		out        OAuthTransaction
		inviteID   sql.NullString
		expiresStr string
		createdStr string
	)
	err := s.q().QueryRowContext(ctx, `
		DELETE FROM oauth_transactions
		WHERE id_hash = ? AND expires_at > ?
		RETURNING provider, state, pkce_verifier, return_to, invite_id, expires_at, created_at`,
		hash, nowStamp,
	).Scan(&out.Provider, &out.State, &out.PKCEVerifier, &out.ReturnTo, &inviteID, &expiresStr, &createdStr)
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthTransaction{}, ErrNotFound
	}
	if err != nil {
		return OAuthTransaction{}, err
	}
	out.InviteID = inviteID.String
	out.ExpiresAt = *database.ParseTime(sql.NullString{String: expiresStr, Valid: true})
	out.CreatedAt = *database.ParseTime(sql.NullString{String: createdStr, Valid: true})
	return out, nil
}
