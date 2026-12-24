package jobstore

import (
	"context"
	"encoding/json"
)

type ExportedEvent struct {
	JobID   string          `json:"job_id"`
	Seq     int64           `json:"seq"`
	Type    string          `json:"type"`
	Version int             `json:"version"`
	Actor   string          `json:"actor"`
	At      string          `json:"at"`
	Body    json.RawMessage `json:"body"`
}

func (s *Store) ExportEvents(ctx context.Context, jobID string) ([]ExportedEvent, error) {
	rows, err := s.pool.ListJobEvents(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	exported := make([]ExportedEvent, len(rows))
	for i, row := range rows {
		exported[i] = ExportedEvent{
			JobID: row.JobID, Seq: row.Seq, Type: row.Type, Version: int(row.Version), Actor: row.Actor, At: row.At,
			Body: json.RawMessage(row.Body),
		}
	}
	return exported, nil
}
