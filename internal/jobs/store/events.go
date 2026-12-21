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

// The transaction must already hold the job, so two appends to one job never run at
// once. appendEvent stores the job as the transaction left it, so it comes after every
// write to the job's row and touches.
func appendEvent(ctx context.Context, tx transaction, jobID, actor string, body eventsv1.Body, now time.Time) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", body.Type(), err)
	}
	left, err := takeSnapshot(ctx, tx, jobID)
	if err != nil {
		return err
	}
	if err = tx.AppendJobEvent(ctx, sqlitedb.AppendJobEventParams{
		JobID: jobID, Type: string(body.Type()), Version: int64(body.Version()), Body: string(encoded), Actor: actor, At: database.Stamp(now), Snapshot: left,
	}); err != nil {
		return err
	}
	tx.changed(jobID, "")
	return nil
}

func createdActor(by string) string {
	if by == "" {
		return authorJidoka
	}
	return by
}

func (s *Store) Events(ctx context.Context, jobID string) ([]eventsv1.Record, error) {
	rows, err := s.pool.ListJobEvents(ctx, jobID)
	if err != nil {
		return nil, err
	}
	return records(rows)
}

func (s *Store) EventsAfter(ctx context.Context, jobID string, seq int64, limit int) ([]eventsv1.Record, error) {
	rows, err := s.pool.ListJobEventsAfter(ctx, sqlitedb.ListJobEventsAfterParams{JobID: jobID, After: seq, Page: int64(limit)})
	if err != nil {
		return nil, err
	}
	return records(rows)
}

func (s *Store) LastEventSeq(ctx context.Context, jobID string) (int64, error) {
	return s.pool.LastJobEventSeq(ctx, jobID)
}

func records(rows []sqlitedb.JobEvent) ([]eventsv1.Record, error) {
	records := make([]eventsv1.Record, len(rows))
	for i, row := range rows {
		at, err := time.Parse(time.RFC3339Nano, row.At)
		if err != nil {
			return nil, fmt.Errorf("event %d of job %s: %w", row.Seq, row.JobID, err)
		}
		records[i] = eventsv1.Record{
			Seq: row.Seq, Type: eventsv1.Type(row.Type), Version: int(row.Version), Actor: row.Actor, At: at, Body: json.RawMessage(row.Body),
		}
	}
	return records, nil
}
