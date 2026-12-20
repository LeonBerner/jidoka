package jobstore

import (
	"context"
	"database/sql"
)

// Snapshot is the factory snapshot a run is queued with. QueueRun records
// Hash on the run. It calls Keep inside the transaction tx that inserts the
// run, before the insert, so the factory's lock on the snapshot row is taken
// first.
// factory.Store.ForRun builds one.
type Snapshot interface {
	Hash() string
	Keep(ctx context.Context, tx *sql.Tx) error
}

// SnapshotsInUse lists the hashes of the factory snapshots that queued and
// running runs use, and that jobs keep for every run. It reads them inside the
// caller's transaction tx. A prune must not delete them while those runs and jobs exist.
func (s *Store) SnapshotsInUse(ctx context.Context, tx *sql.Tx) ([]string, error) {
	used, err := s.runs.ActiveSnapshots(ctx, tx)
	if err != nil {
		return nil, err
	}
	kept, err := s.bind(tx).ListKeptSnapshots(ctx)
	return append(used, kept...), err
}
