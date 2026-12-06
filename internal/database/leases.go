package database

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Leases is leader election over the leader_leases table, the one table the
// database owns: replicas of the control plane compete for a named lease, and
// the holder of an unexpired one is the leader.
type Leases struct {
	db  *DB
	now func() time.Time
}

// NewLeases returns the leases kept in db.
func NewLeases(db *DB) *Leases { return &Leases{db: db, now: time.Now} }

// SetClock replaces the clock the leases expire by. Tests use it.
func (l *Leases) SetClock(now func() time.Time) { l.now = now }

// AcquireOrRenew atomically acquires an unheld or expired lease, or renews a
// lease already held by holderID. It returns true if holderID holds the lease
// after the call, or false if another holder holds an unexpired lease.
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
	res, err := l.db.Q().ExecContext(ctx, `
		INSERT INTO leader_leases(name, holder_id, lease_expires_at) VALUES(?, ?, ?)
		ON CONFLICT(name) DO UPDATE
		  SET holder_id = excluded.holder_id, lease_expires_at = excluded.lease_expires_at
		  WHERE leader_leases.holder_id = excluded.holder_id
		     OR leader_leases.lease_expires_at <= ?`,
		name, holderID, expStamp, nowStamp,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Release deletes a lease if holderID currently holds it.
func (l *Leases) Release(ctx context.Context, name, holderID string) error {
	name = strings.TrimSpace(name)
	holderID = strings.TrimSpace(holderID)
	if name == "" || holderID == "" {
		return nil
	}
	_, err := l.db.Q().ExecContext(ctx, `DELETE FROM leader_leases WHERE name = ? AND holder_id = ?`, name, holderID)
	return err
}
