package jobstore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// RequestKey is the source key of the request that made a job, or empty when
// it has none.
func (s *Store) RequestKey(ctx context.Context, jobID string) (string, error) {
	key, err := s.pool.GetRequestKey(ctx, sqlitedb.GetRequestKeyParams{JobID: jobID, Kind: EntryRequest})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return key.String, err
}
