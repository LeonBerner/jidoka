package jobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// appendEvent writes body to the job's event log, numbered after its last event.
// The transaction must already hold the job, which is how two appends to one job
// never run at once. A missed lock fails on the primary key, and never leaves a gap
// or a duplicate.
func appendEvent(ctx context.Context, q queries, jobID, actor string, body eventsv1.Body, now time.Time) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", body.Type(), err)
	}
	return q.AppendJobEvent(ctx, sqlitedb.AppendJobEventParams{
		JobID: jobID, Type: string(body.Type()), Version: int64(body.Version()), Body: string(encoded), Actor: actor, At: database.Stamp(now),
	})
}

// createdActor is who created a job: the person, or Jidoka when intake names none.
func createdActor(by string) string {
	if by == "" {
		return authorJidoka
	}
	return by
}

// Events lists a job's event log, oldest first.
func (s *Store) Events(ctx context.Context, jobID string) ([]eventsv1.Record, error) {
	rows, err := s.pool.ListJobEvents(ctx, jobID)
	if err != nil {
		return nil, err
	}
	records := make([]eventsv1.Record, len(rows))
	for i, row := range rows {
		at, err := time.Parse(time.RFC3339Nano, row.At)
		if err != nil {
			return nil, fmt.Errorf("event %d of job %s: %w", row.Seq, jobID, err)
		}
		records[i] = eventsv1.Record{
			Seq: row.Seq, Type: eventsv1.Type(row.Type), Version: int(row.Version), Actor: row.Actor, At: at, Body: json.RawMessage(row.Body),
		}
	}
	return records, nil
}
