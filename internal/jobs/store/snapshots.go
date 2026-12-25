package jobstore

import (
	"context"
	"database/sql"
)

// QueueRun calls Keep before it inserts the run, so the factory's lock on the
// snapshot row is taken first.
type Snapshot interface {
	Hash() string
	Keep(ctx context.Context, tx *sql.Tx) error
}

// A prune must not delete the snapshots that SnapshotsInUse lists while those
// runs and jobs exist.
func (s *Store) SnapshotsInUse(ctx context.Context, tx *sql.Tx) ([]string, error) {
	q := s.bind(tx)
	used, err := activeSnapshots(ctx, q)
	if err != nil {
		return nil, err
	}
	kept, err := q.ListKeptSnapshots(ctx)
	return append(used, kept...), err
}
