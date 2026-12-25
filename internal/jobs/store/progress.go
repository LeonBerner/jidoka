package jobstore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

func (s *Store) RequestKey(ctx context.Context, jobID string) (string, error) {
	key, err := s.pool.GetRequestKey(ctx, sqlitedb.GetRequestKeyParams{JobID: jobID, Kind: record.EntryRequest})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return key.String, err
}
