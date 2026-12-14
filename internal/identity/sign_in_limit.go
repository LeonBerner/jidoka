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
	// DefaultSignInAttempts is how many attempts to sign in a client may make
	// at once. It earns one back every SignInInterval, up to that many.
	DefaultSignInAttempts = 10
	// SignInInterval is how long a client takes to earn back one attempt to
	// sign in: 20 a minute.
	SignInInterval = 3 * time.Second
)

// AllowSignIn counts an attempt to sign in from client, an address, and
// reports whether it is within the limit. The limit is a token bucket in the
// database, so it holds across every process that serves sign-in. An IPv6
// address counts with the rest of its /64, which one subscriber usually holds
// whole, so changing the low bits does not buy more attempts. An address in a
// NAT64 range counts as the IPv4 address it carries.
func (s *Store) AllowSignIn(ctx context.Context, client string) (bool, error) {
	client = signInBucket(client)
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

// nat64 and nat64Local are the ranges in which NAT64 and SIIT write every IPv4
// client as IPv6, in the last 32 bits. Counted by its /64, every IPv4 client
// behind NAT64 would share one limit.
var (
	nat64      = netip.MustParsePrefix("64:ff9b::/96")
	nat64Local = netip.MustParsePrefix("64:ff9b:1::/48")
)

// signInBucket names the limit that counts an attempt from client: an IPv4
// address, also when NAT64 writes it as IPv6, an IPv6 /64, or "unknown" when
// client is not an address.
func signInBucket(client string) string {
	addr, err := netip.ParseAddr(client)
	if err != nil {
		return "unknown"
	}
	addr = addr.Unmap().WithZone("")
	if nat64.Contains(addr) || nat64Local.Contains(addr) {
		ipv6 := addr.As16()
		addr = netip.AddrFrom4([4]byte(ipv6[12:]))
	}
	if addr.Is4() {
		return addr.String()
	}
	prefix, _ := addr.Prefix(64)
	return prefix.String()
}

// SetSignInAttempts replaces how many attempts to sign in a client may make at
// once. Tests that sign in many times from one address raise it.
func (s *Store) SetSignInAttempts(attempts int) { s.signInAttempts = attempts }

// deletePaidOffSignInLimits deletes the buckets that are full again, which
// limit no more than no bucket does.
func (s *Store) deletePaidOffSignInLimits(ctx context.Context, now time.Time) error {
	return s.pool.DeleteSignInLimitsPaidOffBy(ctx, now.UnixMilli())
}
