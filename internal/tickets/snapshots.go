package tickets

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// SnapshotKeeper asks the factory module to store the snapshot a run is queued
// with, or to mark it as used. QueueRun calls it inside the transaction tx that
// inserts the run, before the insert, so the factory's lock on the snapshot row
// is taken first. factory.Store.UseSnapshot does this.
type SnapshotKeeper func(ctx context.Context, tx database.Querier) error

// SnapshotsInUse lists the hashes of the factory snapshots that queued or
// running runs were queued with, on tx. It implements factory.Runs, so a prune
// leaves those snapshots alone.
func (s *Store) SnapshotsInUse(ctx context.Context, tx database.Querier) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT factory_snapshot FROM runs WHERE factory_snapshot<>'' AND status IN (?,?)`, runs.Queued, runs.Running)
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
