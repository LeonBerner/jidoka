package identity

import (
	"fmt"
	"net/netip"
	"testing"
	"time"
)

func TestTheSignInLimitCountsAnIPv6AddressByIts64(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	try := func(client string) bool {
		t.Helper()
		allowed, err := store.AllowSignIn(ctx, netip.MustParseAddr(client))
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
}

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
		allowed, err := store.AllowSignIn(ctx, netip.MustParseAddr(client))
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
