// Package identity stores who can act: team members, their browser sessions,
// invites, API tokens and the state of a GitHub sign-in. It owns those tables,
// and no other module reads or writes them.
package identity

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
)

// ErrNotFound means no user, session, invite, token or sign-in matches.
var ErrNotFound = errors.New("not found")

// Runners is the part of the fleet that identity tells when a token ends: a
// runner that used it has no way to come back, so it leaves the fleet.
type Runners interface {
	// ForgetRunner removes a runner by name inside identity's transaction tx.
	// It is no error when there is none.
	ForgetRunner(ctx context.Context, tx database.Querier, name string) error
}

type Store struct {
	db      *database.DB
	runners Runners
	now     func() time.Time
}

type querier = database.Querier

// New returns the store of identity in db. The caller opened db and closes it.
func New(db *database.DB, runners Runners) *Store {
	return &Store{db: db, runners: runners, now: time.Now}
}

// SetClock replaces the store's clock. Tests use it.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func (s *Store) q() querier { return s.db.Q() }

func (s *Store) forUpdate() string { return s.db.ForUpdate() }

func (s *Store) inTx(ctx context.Context, work func(querier) error) error {
	return s.db.InTx(ctx, work)
}

func randomHex(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

// lockAuthState serializes the transaction against every other one that
// provisions users or invites, by writing the singleton auth_state row.
func lockAuthState(ctx context.Context, tx querier) error {
	_, err := tx.ExecContext(ctx, `UPDATE auth_state SET id = id WHERE id = 1`)
	return err
}
