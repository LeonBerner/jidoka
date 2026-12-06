package database

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database/internal/sqlitedb"
)

// Leases is leader election over the leader_leases table, the one table the
// database owns: replicas of the control plane compete for a named lease, and
// the holder of an unexpired one is the leader.
type Leases struct {
	queries queries
	now     func() time.Time
}

// NewLeases returns the leases kept in db.
func NewLeases(db *DB) *Leases {
	return &Leases{queries: bind(db.Engine())(db.Pool()), now: time.Now}
}

// SetClock replaces the clock the leases expire by. Tests use it.
func (l *Leases) SetClock(now func() time.Time) { l.now = now }

// AcquireOrRenew acquires an unheld or expired lease, or renews a lease already
// held by holderID. It returns true if holderID holds the lease after the call,
// or false if another holder holds an unexpired lease. Two replicas never both
// get true.
func (l *Leases) AcquireOrRenew(ctx context.Context, name, holderID string, ttl time.Duration) (bool, error) {
	name = strings.TrimSpace(name)
	holderID = strings.TrimSpace(holderID)
	if name == "" || holderID == "" {
		return false, errors.New("lease name and holder ID are required")
	}
	if ttl <= 0 {
		return false, errors.New("lease TTL must be positive")
	}
	now := l.now().UTC()
	nowStamp := Stamp(now)
	expStamp := Stamp(now.Add(ttl))
	// Each statement changes a row only when no other holder has an unexpired
	// lease, so two replicas never both win, whichever order their statements
	// interleave in.
	taken, err := l.queries.TakeLease(ctx, sqlitedb.TakeLeaseParams{
		HolderID: holderID, LeaseExpiresAt: expStamp, Name: name, Now: nowStamp,
	})
	if err != nil || taken > 0 {
		return taken > 0, err
	}
	created, err := l.queries.CreateLease(ctx, sqlitedb.CreateLeaseParams{Name: name, HolderID: holderID, LeaseExpiresAt: expStamp})
	return created > 0, err
}

// Release deletes a lease if holderID currently holds it.
func (l *Leases) Release(ctx context.Context, name, holderID string) error {
	name = strings.TrimSpace(name)
	holderID = strings.TrimSpace(holderID)
	if name == "" || holderID == "" {
		return nil
	}
	return l.queries.ReleaseLease(ctx, sqlitedb.ReleaseLeaseParams{Name: name, HolderID: holderID})
}
