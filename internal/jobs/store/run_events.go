package jobstore

import (
	"context"
	"encoding/json"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// IngestEvents stores a running run's activity in order and returns the highest
// stored sequence. Repeats of stored events are accepted. It returns
// ErrNotFound for a run that does not exist, ErrNotActive for one that is not
// running and ErrInvalidEvents for a batch it refuses. After the transaction
// commits with at least one new event, it calls the hook OnOutput set. The caller
// checks that the run belongs to its runner.
func (s *Store) IngestEvents(ctx context.Context, runID string, events []json.RawMessage) (int64, error) {
	if len(events) > runnerv1.MaxRunEventBatch {
		return 0, fmt.Errorf("%w: the batch has more than %d events", record.ErrInvalidEvents, runnerv1.MaxRunEventBatch)
	}
	var cursor int64
	var jobID string
	stored := false
	err := s.inTx(ctx, func(tx transaction) error {
		if _, err := lockRunning(ctx, tx, runID); err != nil {
			return err
		}
		var err error
		if jobID, err = jobOfRun(ctx, tx, runID); err != nil {
			return err
		}
		if cursor, err = tx.GetLastEventSequence(ctx, runID); err != nil {
			return err
		}
		now, err := loadProgress(ctx, tx, runID)
		if err != nil {
			return err
		}
		for _, raw := range events {
			var event runnerv1.RunEvent
			if len(raw) > 128<<10 || json.Unmarshal(raw, &event) != nil || event.Sequence < 1 || event.Type == "" {
				return fmt.Errorf("%w: an event is malformed", record.ErrInvalidEvents)
			}
			if event.Sequence <= cursor {
				previous, err := tx.GetEventBody(ctx, sqlitedb.GetEventBodyParams{Run: runID, Sequence: event.Sequence})
				if err != nil {
					return err
				}
				var left, right any
				_ = json.Unmarshal([]byte(previous), &left)
				_ = json.Unmarshal(raw, &right)
				a, _ := json.Marshal(left)
				b, _ := json.Marshal(right)
				if string(a) != string(b) {
					return fmt.Errorf("%w: event %d differs from the one stored", record.ErrInvalidEvents, event.Sequence)
				}
				continue
			}
			if event.Sequence != cursor+1 {
				return fmt.Errorf("%w: a gap after event %d", record.ErrInvalidEvents, cursor)
			}
			if err = tx.InsertEvent(ctx, sqlitedb.InsertEventParams{Run: runID, Sequence: event.Sequence, Body: string(raw)}); err != nil {
				return err
			}
			cursor = event.Sequence
			stored = true
			now.note(event)
		}
		return saveProgress(ctx, tx, runID, now)
	})
	if err == nil && stored && s.onOutput != nil {
		s.onOutput(jobID, runID)
	}
	return cursor, err
}

func (s *Store) RunEvents(ctx context.Context, runID string, after int64) (runnerv1.RunEventPage, error) {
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
