package jobstore

import (
	"context"
	"database/sql"
	"fmt"
)

// The jobs store also asks a Snapshot for Keep(context.Context, *sql.Tx) error, and refuses one without it.
type Snapshot interface {
	Hash() string
}

type keeper interface {
	Keep(ctx context.Context, tx *sql.Tx) error
}

// Call keep before the insert of the run or the job, so that the transaction
// locks the snapshot first and a prune cannot delete it.
func keep(ctx context.Context, tx transaction, snapshot Snapshot) (string, error) {
	if snapshot == nil {
		return "", nil
	}
	kept, ok := snapshot.(keeper)
	if !ok {
		return "", fmt.Errorf("the jobs store cannot keep factory snapshot %q, which is a %T", snapshot.Hash(), snapshot)
	}
	return snapshot.Hash(), kept.Keep(ctx, tx.Tx)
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
