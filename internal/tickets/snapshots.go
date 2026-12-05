package tickets

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SnapshotGrace is how long an unreferenced factory snapshot is kept. A
// snapshot is saved a moment before the first run that uses it is queued, and
// a replica that still holds it as its current config may queue more later.
const SnapshotGrace = time.Hour

// SaveFactorySnapshot stores the body a hash names. Saving a hash that is
// already stored changes nothing, so every replica may save the same one.
func (s *Store) SaveFactorySnapshot(ctx context.Context, hash string, body []byte) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO factory_snapshots(hash,body,created_at) VALUES(?,?,?) ON CONFLICT(hash) DO NOTHING`, hash, body, stamp(s.now()))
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
// refers to, except keep and those saved within SnapshotGrace. It returns how
// many it deleted.
func (s *Store) PruneFactorySnapshots(ctx context.Context, keep string) (int64, error) {
	res, err := s.q().ExecContext(ctx, `DELETE FROM factory_snapshots
  WHERE hash<>? AND created_at<?
    AND NOT EXISTS (SELECT 1 FROM runs WHERE runs.factory_snapshot=factory_snapshots.hash AND runs.status IN (?,?))`,
		keep, stamp(s.now().Add(-SnapshotGrace)), RunQueued, RunRunning)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
