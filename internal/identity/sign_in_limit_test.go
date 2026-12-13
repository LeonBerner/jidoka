package identity

import (
	"fmt"
	"testing"
	"time"
)

// An IPv6 address shares its limit with the rest of its /64, which one
// subscriber usually holds whole. An IPv4 address written as IPv6, or carried
// in a NAT64 prefix, is the same IPv4 address.
func TestTheSignInLimitCountsAnIPv6AddressByIts64(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	try := func(client string) bool {
		t.Helper()
		allowed, err := store.AllowSignIn(ctx, client)
		if err != nil {
			t.Fatal(err)
		}
		return allowed
	}
	for attempt := range DefaultSignInAttempts {
		if !try(fmt.Sprintf("2001:db8:1:2::%x", attempt+1)) {
			t.Fatalf("attempt %d was refused, want allowed", attempt+1)
		}
	}
	if try("2001:db8:1:2:ffff:ffff:ffff:ffff") {
		t.Fatal("another address in the same /64 was allowed past the limit")
	}
	if !try("2001:db8:1:3::1") {
		t.Fatal("the next /64's first attempt was refused")
	}

	for range DefaultSignInAttempts {
		try("198.51.100.7")
	}
	if try("::ffff:198.51.100.7") {
		t.Fatal("an IPv4 address written as IPv6 was allowed past its limit")
	}

	// Behind NAT64 every IPv4 client is an address in 64:ff9b::/96 or
	// 64:ff9b:1::/48, so each counts as the IPv4 address it carries.
	for range DefaultSignInAttempts {
		try("64:ff9b::203.0.113.7")
	}
	if !try("64:ff9b::203.0.113.8") {
		t.Fatal("another IPv4 client behind NAT64 was refused, want a limit of its own")
	}
	if try("203.0.113.7") {
		t.Fatal("an IPv4 address behind NAT64 was allowed past its limit")
	}
	for range DefaultSignInAttempts {
		try("64:ff9b:1:2::192.0.2.7")
	}
	if !try("64:ff9b:1:2::192.0.2.8") {
		t.Fatal("another IPv4 client behind a local-use NAT64 prefix was refused, want a limit of its own")
	}
}

// Two processes on one database share one limit on a client's attempts to sign
// in, so a tier of replicas does not multiply it. The client earns an attempt
// back each interval, and pruning forgets a client once it has earned back all.
func TestTheSignInLimitHoldsAcrossProcesses(t *testing.T) {
	first := openStore(t)
	second := New(first.db, &fleet{})
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	for _, store := range []*Store{first, second} {
		store.SetClock(func() time.Time { return now })
	}
	ctx := t.Context()
	try := func(store *Store, client string) bool {
		t.Helper()
		allowed, err := store.AllowSignIn(ctx, client)
		if err != nil {
			t.Fatal(err)
		}
		return allowed
	}
	for attempt := range DefaultSignInAttempts {
		if !try([]*Store{first, second}[attempt%2], "198.51.100.1") {
			t.Fatalf("attempt %d was refused, want allowed", attempt+1)
		}
	}
	if try(first, "198.51.100.1") || try(second, "198.51.100.1") {
		t.Fatal("an attempt over the limit was allowed")
	}
	if !try(second, "198.51.100.2") {
		t.Fatal("another client's first attempt was refused")
	}

	now = now.Add(SignInInterval)
	if !try(first, "198.51.100.1") {
		t.Fatal("the attempt earned back after an interval was refused")
	}
	if try(second, "198.51.100.1") {
		t.Fatal("a second attempt in the same interval was allowed")
	}

	now = now.Add(DefaultSignInAttempts * SignInInterval)
	if err := first.PruneExpiredAuth(ctx); err != nil {
		t.Fatal(err)
	}
	var limits int
	if err := first.q().QueryRowContext(ctx, "SELECT COUNT(*) FROM sign_in_limits").Scan(&limits); err != nil {
		t.Fatal(err)
	}
	if limits != 0 {
		t.Fatalf("limits after every client earned back all = %d, want none", limits)
	}
	for attempt := range DefaultSignInAttempts {
		if !try(second, "198.51.100.1") {
			t.Fatalf("attempt %d after pruning was refused, want allowed", attempt+1)
		}
	}
}
