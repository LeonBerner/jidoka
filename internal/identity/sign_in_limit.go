package identity

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
)

const (
	// DefaultSignInAttempts is how many attempts to sign in a client may make
	// at once. It earns one back every SignInInterval, up to that many.
	DefaultSignInAttempts = 10
	// SignInInterval is how long a client takes to earn back one attempt to
	// sign in: 20 a minute.
	SignInInterval = 3 * time.Second
)

// AllowSignIn counts an attempt to sign in from client, an address, and
// reports whether it is within the limit. The limit is a token bucket in the
// database, so it holds across every process that serves sign-in.
func (s *Store) AllowSignIn(ctx context.Context, client string) (bool, error) {
	if client == "" {
		client = "unknown"
	}
	now := s.now().UnixMilli()
	interval := SignInInterval.Milliseconds()
	take := sqlitedb.TakeSignInAttemptParams{
		Client: client, Now: now, Interval: interval,
		Latest: now + int64(s.signInAttempts-1)*interval,
	}
	// Pruning may delete a paid-off bucket between the two statements. It is
	// created again, as it would have been.
	for range 3 {
		if err := s.pool.CreateSignInLimit(ctx, client); err != nil {
			return false, err
		}
		allowed, err := s.pool.TakeSignInAttempt(ctx, take)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		return allowed == 1, err
	}
	return false, errors.New("the sign-in limit of " + client + " kept being deleted")
}

// SetSignInAttempts replaces how many attempts to sign in a client may make at
// once. Tests that sign in many times from one address raise it.
func (s *Store) SetSignInAttempts(attempts int) { s.signInAttempts = attempts }

// deletePaidOffSignInLimits deletes the buckets that are full again, which
// limit no more than no bucket does.
func (s *Store) deletePaidOffSignInLimits(ctx context.Context, now time.Time) error {
	return s.pool.DeleteSignInLimitsPaidOffBy(ctx, now.UnixMilli())
}
