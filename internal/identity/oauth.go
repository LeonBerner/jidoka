package identity

import (
	"context"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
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
	err = s.pool.InsertOAuthTransaction(ctx, sqlitedb.InsertOAuthTransactionParams{
		IDHash:       hashToken(secret),
		Provider:     provider,
		State:        state,
		PkceVerifier: pkceVerifier,
		ReturnTo:     returnTo,
		InviteID:     orNull(inviteID),
		ExpiresAt:    database.Stamp(exp),
		CreatedAt:    database.Stamp(now),
	})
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
	row, err := s.pool.TakeOAuthTransaction(ctx, sqlitedb.TakeOAuthTransactionParams{
		IDHash: hashToken(secret),
		Now:    database.Stamp(s.now().UTC()),
	})
	if err != nil {
		return OAuthTransaction{}, found(err)
	}
	return OAuthTransaction{
		Provider:     row.Provider,
		State:        row.State,
		PKCEVerifier: row.PkceVerifier,
		ReturnTo:     row.ReturnTo,
		InviteID:     row.InviteID.String,
		ExpiresAt:    parseStamp(row.ExpiresAt),
		CreatedAt:    parseStamp(row.CreatedAt),
	}, nil
}
