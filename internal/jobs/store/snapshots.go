package jobstore

import (
	"context"
	"database/sql"
)

// Snapshot is the factory snapshot a run is queued with. QueueRun records
// Hash on the run and calls Keep inside the transaction tx that inserts it,
// before the insert, so the factory's lock on the snapshot row is taken first.
// factory.Store.ForRun builds one.
type Snapshot interface {
	Hash() string
	Keep(ctx context.Context, tx *sql.Tx) error
}

// SnapshotsInUse lists the hashes of the factory snapshots that queued and
// running runs use and that jobs keep for every run, inside the caller's
// transaction tx. A prune must not delete them while those runs and jobs exist.
func (s *Store) SnapshotsInUse(ctx context.Context, tx *sql.Tx) ([]string, error) {
	used, err := s.runs.ActiveSnapshots(ctx, tx)
	if err != nil {
		return nil, err
	}
	kept, err := s.bind(tx).ListKeptSnapshots(ctx)
	return append(used, kept...), err
}

// EvalJobs lists the eval jobs that keep the factory snapshot hash, oldest
// first: the jobs of one eval.
func (s *Store) EvalJobs(ctx context.Context, hash string) ([]Job, error) {
	return toJobs(s.pool.ListEvalJobs(ctx, hash))
}
