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
