// Package identity stores who can act: team members, their browser sessions,
// invites, API tokens and the state of a GitHub sign-in. It owns those tables,
// and no other module reads or writes them.
package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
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
	ForgetRunner(ctx context.Context, tx *sql.Tx, name string) error
}

type Store struct {
	db      *database.DB
	bind    func(conn) queries
	pool    queries
	runners Runners
	now     func() time.Time
	// signInAttempts is how many attempts to sign in a client may make at once.
	signInAttempts int
}

// New returns the store of identity in db. The caller opened db and closes it.
func New(db *database.DB, runners Runners) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), runners: runners, now: time.Now, signInAttempts: DefaultSignInAttempts}
}

// SetClock replaces the store's clock. Tests use it.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

// inTx runs work in a transaction and commits it unless work returns an error.
func (s *Store) inTx(ctx context.Context, work func(transaction) error) error {
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		return work(transaction{queries: s.bind(tx), raw: tx})
	})
}

func randomHex(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}
