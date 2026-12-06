package tickets

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// SnapshotGrace is how long a factory snapshot that no queued or running run
// uses survives after it was last used to queue a run.
const SnapshotGrace = time.Hour

// useFactorySnapshot makes sure the snapshot a run is queued with is stored,
// and marks it as used now. It runs in the transaction that inserts the run.
//
// The UPDATE comes first so that it takes the row lock: a prune that meets the
// row while this transaction is open waits for it, then sees the new used_at
// and skips the row. That is what keeps PruneFactorySnapshots from deleting a
// snapshot between a queue's write and its commit, which READ COMMITTED would
// otherwise allow.
func useFactorySnapshot(ctx context.Context, q querier, hash string, body []byte, now time.Time) error {
	if hash == "" {
		return nil
	}
	used := database.Stamp(now)
	res, err := q.ExecContext(ctx, `UPDATE factory_snapshots SET used_at=? WHERE hash=?`, used, hash)
	if err != nil {
		return err
	}
	if touched, err := res.RowsAffected(); err != nil || touched > 0 {
		return err
	}
	// A snapshot another queue inserted a moment ago is just as good, so a
	// conflict is not an error.
	_, err = q.ExecContext(ctx, `INSERT INTO factory_snapshots(hash,body,used_at) VALUES(?,?,?) ON CONFLICT(hash) DO NOTHING`, hash, body, used)
	return err
}

// FactorySnapshot returns the body a hash names, or ErrNotFound.
func (s *Store) FactorySnapshot(ctx context.Context, hash string) ([]byte, error) {
	var body []byte
	err := s.q().QueryRowContext(ctx, `SELECT body FROM factory_snapshots WHERE hash=?`, hash).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return body, err
}

// PruneFactorySnapshots deletes the snapshots that no queued or running run
// refers to, except keep and those used within SnapshotGrace. It returns how
// many it deleted.
//
// A run's snapshot is stored or touched by QueueRun, in the run's own
// transaction, and the touch locks the row. The used_at test in this DELETE is
// re-evaluated after waiting for such a lock, so a snapshot a queue is about to
// commit a run for is never deleted, even though this statement cannot see
// that uncommitted run.
func (s *Store) PruneFactorySnapshots(ctx context.Context, keep string) (int64, error) {
	res, err := s.q().ExecContext(ctx, `DELETE FROM factory_snapshots
  WHERE hash<>? AND used_at<?
    AND NOT EXISTS (SELECT 1 FROM runs WHERE runs.factory_snapshot=factory_snapshots.hash AND runs.status IN (?,?))`,
		keep, database.Stamp(s.now().Add(-SnapshotGrace)), runs.Queued, runs.Running)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
