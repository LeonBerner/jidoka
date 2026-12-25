package identity

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"time"

	"github.com/LeonBerner/jidoka/internal/identity/internal/sqlitedb"
)

const (
	DefaultSignInAttempts = 10
	SignInInterval        = 3 * time.Second
)

// AllowSignIn wants the IPv4 address of a client whose address carries one, or
// the IPv4 clients behind NAT64 share one limit.
func (s *Store) AllowSignIn(ctx context.Context, from netip.Addr) (bool, error) {
	client := signInBucket(from)
	now := s.now().UnixMilli()
	interval := SignInInterval.Milliseconds()
	take := sqlitedb.TakeSignInAttemptParams{
		Client: client, Now: now, Interval: interval,
		Latest: now + int64(s.signInAttempts-1)*interval,
	}
	// Pruning may delete a paid-off bucket between the two statements. The
	// loop then creates it again, and a new bucket is the same as a paid-off one.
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

func signInBucket(client netip.Addr) string {
	if !client.IsValid() {
		return "unknown"
	}
	if client.Is4() {
		return client.String()
	}
	prefix, _ := client.Prefix(64)
	return prefix.String()
}

func (s *Store) SetSignInAttempts(attempts int) { s.signInAttempts = attempts }

func (s *Store) deletePaidOffSignInLimits(ctx context.Context, now time.Time) error {
	return s.pool.DeleteSignInLimitsPaidOffBy(ctx, now.UnixMilli())
}
