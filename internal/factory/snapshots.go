package factory

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory/internal/sqlitedb"
)

// SnapshotGrace is how long, at least, an unused factory snapshot survives
// after it was last used to queue a run. A snapshot is unused when no queued or
// running run uses it.
const SnapshotGrace = time.Hour

// snapshotTouchEvery is how stale a snapshot's used_at gets before a queue
// moves it on. Most queues only read it, so the queues of one factory do not
// wait for each other to write the row. A prune adds it to SnapshotGrace, so
// the grace still runs from the last queue.
const snapshotTouchEvery = SnapshotGrace / 4

// RunSnapshot is the snapshot a run is queued with, as jobstore.Store.QueueRun
// takes it. Keep stores it and marks it as used.
type RunSnapshot struct {
	store *Store
	hash  string
	body  []byte
}

func (s *Store) ForRun(hash string, body []byte) RunSnapshot {
	return RunSnapshot{store: s, hash: hash, body: body}
}

func (r RunSnapshot) Hash() string { return r.hash }

func (r RunSnapshot) Keep(ctx context.Context, tx *sql.Tx) error {
	return r.store.UseSnapshot(ctx, tx, r.hash, r.body)
}

// UseSnapshot makes sure the snapshot a run is queued with is stored, and marks
// it as used. The queue calls it in the transaction tx that inserts the run.
//
// It shares the row's lock until tx ends. Queues do not wait for each other.
// A prune that wants to delete the row waits for tx to commit and then sees
// its run (see PruneSnapshots). It writes used_at only when that is older
// than snapshotTouchEvery.
func (s *Store) UseSnapshot(ctx context.Context, tx *sql.Tx, hash string, body []byte) error {
	queries := s.bind(tx)
	now := s.now()
	used := database.Stamp(now)
	usedAt, err := queries.ShareSnapshot(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		// A snapshot another queue inserted a moment ago is just as good, so a
		// conflict is not an error.
		return queries.InsertSnapshot(ctx, sqlitedb.InsertSnapshotParams{Hash: hash, Body: body, UsedAt: used})
	}
	if err != nil {
		return err
	}
	stale := database.Stamp(now.Add(-snapshotTouchEvery))
	if usedAt >= stale {
		return nil
	}
	return queries.TouchSnapshot(ctx, sqlitedb.TouchSnapshotParams{UsedAt: used, Hash: hash, Stale: stale})
}

func (s *Store) Snapshot(ctx context.Context, hash string) ([]byte, error) {
	body, err := s.pool.GetSnapshot(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return body, err
}

// PruneSnapshots deletes the snapshots that the store's users do not refer
// to, except keep and those used within SnapshotGrace. It returns how many it
// deleted.
//
// An eval job keeps its snapshot from creation until it is deleted. It stores
// or uses the snapshot in the transaction that inserts it, just as a queue
// does. So the argument below holds for it too.
//
// It locks the stale rows first, and only then asks which snapshots are in
// use. A run becomes queued only through UseSnapshot, in a transaction that
// shares the row's lock or inserts the row.
//
// Take a queue that commits a run on a stale row. If it shared the lock before
// the prune's lock, the prune waited for its commit. So the question, asked
// later, sees its run, and the prune keeps that row. If it asked for the lock
// after, it waited for the prune to commit, then found no row and inserted the
// snapshot again. A row that a queue inserts is not stale.
//
// Runs that were queued when the question was asked are in the answer. A run
// never becomes queued or running again after it ended. So the answer cannot
// go stale in a way that matters. SQLite runs one writing transaction at a
// time, which keeps the same order.
func (s *Store) PruneSnapshots(ctx context.Context, keep string) (int64, error) {
	var deleted int64
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		queries := s.bind(tx)
		cutoff := database.Stamp(s.now().Add(-SnapshotGrace - snapshotTouchEvery))
		stale, err := queries.LockStaleSnapshots(ctx, sqlitedb.LockStaleSnapshotsParams{Keep: keep, Cutoff: cutoff})
		if err != nil || len(stale) == 0 {
			return err
		}
		inUse, err := s.users.SnapshotsInUse(ctx, tx)
		if err != nil {
			return err
		}
		used := map[string]bool{}
		for _, hash := range inUse {
			used[hash] = true
		}
		for _, hash := range stale {
			if used[hash] {
				continue
			}
			removed, err := queries.DeleteSnapshot(ctx, hash)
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
