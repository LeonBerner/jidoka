package factory

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory/internal/sqlitedb"
)

// SnapshotGrace is how long a factory snapshot that no queued or running run
// uses survives after it was last used to queue a run.
const SnapshotGrace = time.Hour

// RunSnapshot is the snapshot a run is queued with, as jobstore.Store.QueueRun
// takes it. Keep stores it and marks it as used.
type RunSnapshot struct {
	store *Store
	hash  string
	body  []byte
}

// ForRun returns the snapshot hash with its body, for queueing a run with it.
func (s *Store) ForRun(hash string, body []byte) RunSnapshot {
	return RunSnapshot{store: s, hash: hash, body: body}
}

func (r RunSnapshot) Hash() string { return r.hash }

func (r RunSnapshot) Keep(ctx context.Context, tx *sql.Tx) error {
	return r.store.UseSnapshot(ctx, tx, r.hash, r.body)
}

// UseSnapshot makes sure the snapshot a run is queued with is stored, and marks
// it as used now. The queue calls it in the transaction tx that inserts the
// run.
//
// The UPDATE comes first so that it takes the row lock: a prune that meets the
// row while this transaction is open waits for it, then sees the new used_at
// and skips the row. That is what keeps PruneSnapshots from deleting a
// snapshot between a queue's write and its commit, which READ COMMITTED would
// otherwise allow.
func (s *Store) UseSnapshot(ctx context.Context, tx *sql.Tx, hash string, body []byte) error {
	queries := s.bind(tx)
	used := database.Stamp(s.now())
	touched, err := queries.TouchSnapshot(ctx, sqlitedb.TouchSnapshotParams{UsedAt: used, Hash: hash})
	if err != nil || touched > 0 {
		return err
	}
	// A snapshot another queue inserted a moment ago is just as good, so a
	// conflict is not an error.
	return queries.InsertSnapshot(ctx, sqlitedb.InsertSnapshotParams{Hash: hash, Body: body, UsedAt: used})
}

// Snapshot returns the body a hash names, or ErrNotFound.
func (s *Store) Snapshot(ctx context.Context, hash string) ([]byte, error) {
	body, err := s.pool.GetSnapshot(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return body, err
}

// PruneSnapshots deletes the snapshots that none of the store's users refers
// to, except keep and those used within SnapshotGrace. It returns how many it
// deleted.
//
// An eval job keeps its snapshot from creation until it is deleted, and it
// stores or touches the snapshot in the transaction that inserts it, just as a
// queue does, so the argument below holds for it too.
//
// It asks which snapshots runs use first, and then deletes the stale ones one
// at a time. Each DELETE repeats the used_at test, and that keeps a snapshot
// that a queue is about to commit a run for. A run becomes queued only through
// UseSnapshot, in its own transaction, and the touch there locks the row. A
// DELETE that meets the lock waits for that transaction, then evaluates its
// WHERE again on the row the queue wrote. There used_at is now, so the row is
// skipped. A DELETE that gets the lock first makes the queue's UPDATE find no
// row, so the queue inserts the snapshot again. Runs that were already queued
// when the question was asked are in the answer, and a run never becomes
// queued or running again after it ended, so the answer cannot go stale in a
// way that matters.
func (s *Store) PruneSnapshots(ctx context.Context, keep string) (int64, error) {
	var deleted int64
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		used := map[string]bool{}
		for _, user := range s.users {
			inUse, err := user.SnapshotsInUse(ctx, tx)
			if err != nil {
				return err
			}
			for _, hash := range inUse {
				used[hash] = true
			}
		}
		queries := s.bind(tx)
		cutoff := database.Stamp(s.now().Add(-SnapshotGrace))
		stale, err := queries.ListStaleSnapshots(ctx, sqlitedb.ListStaleSnapshotsParams{Keep: keep, Cutoff: cutoff})
		if err != nil {
			return err
		}
		for _, hash := range stale {
			if used[hash] {
				continue
			}
			removed, err := queries.DeleteStaleSnapshot(ctx, sqlitedb.DeleteStaleSnapshotParams{Hash: hash, Cutoff: cutoff})
			if err != nil {
				return err
			}
			deleted += removed
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}
