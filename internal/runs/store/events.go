package runstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

// IngestEvents stores a running run's activity in order and returns the highest
// stored sequence. Repeats of stored events are accepted. It returns
// ErrNotFound for a run that does not exist and ErrNotActive for one that is
// not running. After the transaction commits with at least one new event, it
// calls the hook OnOutput set.
func (s *Store) IngestEvents(ctx context.Context, runID string, events []json.RawMessage) (int64, error) {
	if len(events) > runnerv1.MaxRunEventBatch {
		return 0, errors.New("event batch too large")
	}
	var cursor int64
	var jobID string
	stored := false
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.LockRunning(ctx, tx, runID); err != nil {
			return err
		}
		queries := s.bind(tx)
		var err error
		if jobID, err = s.JobOf(ctx, tx, runID); err != nil {
			return err
		}
		if cursor, err = queries.GetLastEventSequence(ctx, runID); err != nil {
			return err
		}
		now, err := loadProgress(ctx, queries, runID)
		if err != nil {
			return err
		}
		for _, raw := range events {
			var event runnerv1.RunEvent
			if len(raw) > 128<<10 || json.Unmarshal(raw, &event) != nil || event.Sequence < 1 || event.Type == "" {
				return errors.New("invalid run event")
			}
			if event.Sequence <= cursor {
				previous, err := queries.GetEventBody(ctx, sqlitedb.GetEventBodyParams{Run: runID, Sequence: event.Sequence})
				if err != nil {
					return err
				}
				var left, right any
				_ = json.Unmarshal([]byte(previous), &left)
				_ = json.Unmarshal(raw, &right)
				a, _ := json.Marshal(left)
				b, _ := json.Marshal(right)
				if string(a) != string(b) {
					return errors.New("event sequence payload conflict")
				}
				continue
			}
			if event.Sequence != cursor+1 {
				return fmt.Errorf("event sequence gap after %d", cursor)
			}
			if err = queries.InsertEvent(ctx, sqlitedb.InsertEventParams{Run: runID, Sequence: event.Sequence, Body: string(raw)}); err != nil {
				return err
			}
			cursor = event.Sequence
			stored = true
			now.note(event)
		}
		return saveProgress(ctx, queries, runID, now)
	})
	if err == nil && stored && s.onOutput != nil {
		s.onOutput(jobID, runID)
	}
	return cursor, err
}

// Events returns one page of a run's activity after a cursor.
func (s *Store) Events(ctx context.Context, runID string, after int64) (runnerv1.RunEventPage, error) {
	page := runnerv1.RunEventPage{Cursor: after, Events: []json.RawMessage{}}
	rows, err := s.pool.ListEvents(ctx, sqlitedb.ListEventsParams{Run: runID, After: after})
	if err != nil {
		return page, err
	}
	for _, row := range rows {
		page.Cursor = row.Sequence
		page.Events = append(page.Events, json.RawMessage(row.Body))
	}
	return page, nil
}
