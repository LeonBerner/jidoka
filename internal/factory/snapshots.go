package factory

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
)

// SnapshotGrace is how long a factory snapshot that no queued or running run
// uses survives after it was last used to queue a run.
const SnapshotGrace = time.Hour

// RunSnapshot is the snapshot a run is queued with, as tickets.QueueRun takes
// it. Keep stores it and marks it as used.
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

func (r RunSnapshot) Keep(ctx context.Context, tx database.Querier) error {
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
func (s *Store) UseSnapshot(ctx context.Context, tx database.Querier, hash string, body []byte) error {
	used := database.Stamp(s.now())
	res, err := tx.ExecContext(ctx, `UPDATE factory_snapshots SET used_at=? WHERE hash=?`, used, hash)
	if err != nil {
		return err
	}
	if touched, err := res.RowsAffected(); err != nil || touched > 0 {
		return err
	}
	// A snapshot another queue inserted a moment ago is just as good, so a
	// conflict is not an error.
	_, err = tx.ExecContext(ctx, `INSERT INTO factory_snapshots(hash,body,used_at) VALUES(?,?,?) ON CONFLICT(hash) DO NOTHING`, hash, body, used)
	return err
}

// Snapshot returns the body a hash names, or ErrNotFound.
func (s *Store) Snapshot(ctx context.Context, hash string) ([]byte, error) {
	var body []byte
	err := s.db.Q().QueryRowContext(ctx, `SELECT body FROM factory_snapshots WHERE hash=?`, hash).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return body, err
}

// PruneSnapshots deletes the snapshots that no queued or running run refers
// to, except keep and those used within SnapshotGrace. It returns how many it
// deleted.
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
	err := s.db.InTx(ctx, func(tx database.Querier) error {
		inUse, err := s.runs.SnapshotsInUse(ctx, tx)
		if err != nil {
			return err
		}
		used := make(map[string]bool, len(inUse))
		for _, hash := range inUse {
			used[hash] = true
		}
		cutoff := database.Stamp(s.now().Add(-SnapshotGrace))
		stale, err := staleSnapshots(ctx, tx, keep, cutoff)
		if err != nil {
			return err
		}
		for _, hash := range stale {
			if used[hash] {
				continue
			}
			res, err := tx.ExecContext(ctx, `DELETE FROM factory_snapshots WHERE hash=? AND used_at<?`, hash, cutoff)
			if err != nil {
				return err
			}
			removed, err := res.RowsAffected()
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

// staleSnapshots lists the snapshots other than keep that were last used before cutoff.
func staleSnapshots(ctx context.Context, tx database.Querier, keep, cutoff string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT hash FROM factory_snapshots WHERE hash<>? AND used_at<?`, keep, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hashes []string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}
		hashes = append(hashes, hash)
	}
	return hashes, rows.Err()
}
