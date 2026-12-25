package jobstore

import (
	"context"
	"encoding/json"

	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

func (s *Store) ExportEvents(ctx context.Context, jobID string) ([]record.ExportedEvent, error) {
	rows, err := s.pool.ListJobEvents(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, record.ErrNotFound
	}
	exported := make([]record.ExportedEvent, len(rows))
	for i, row := range rows {
		exported[i] = record.ExportedEvent{
			JobID: row.JobID, Seq: row.Seq, Type: row.Type, Version: int(row.Version), Actor: row.Actor, At: row.At,
			Body: json.RawMessage(row.Body),
		}
	}
	return exported, nil
}
