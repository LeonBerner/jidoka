package runstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
)

// IngestEvents stores a running run's activity in order and returns the highest
// stored sequence. Repeats of stored events are accepted. It returns
// ErrNotFound for a run that does not exist and ErrNotActive for one that is
// not running.
func (s *Store) IngestEvents(ctx context.Context, runID string, events []json.RawMessage) (int64, error) {
	if len(events) > runnerv1.MaxRunEventBatch {
		return 0, errors.New("event batch too large")
	}
	var cursor int64
	err := s.db.InTx(ctx, func(tx database.Querier) error {
		if _, err := s.LockRunning(ctx, tx, runID); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sequence),0) FROM run_activity_events WHERE run=?`, runID).Scan(&cursor); err != nil {
			return err
		}
		now, err := loadProgress(ctx, tx, runID)
		if err != nil {
			return err
		}
		for _, raw := range events {
			var event runnerv1.RunEvent
			if len(raw) > 128<<10 || json.Unmarshal(raw, &event) != nil || event.Sequence < 1 || event.Type == "" {
				return errors.New("invalid run event")
			}
			if event.Sequence <= cursor {
				var previous string
				if err = tx.QueryRowContext(ctx, `SELECT body FROM run_activity_events WHERE run=? AND sequence=?`, runID, event.Sequence).Scan(&previous); err != nil {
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
			if _, err = tx.ExecContext(ctx, `INSERT INTO run_activity_events(run,sequence,body) VALUES(?,?,?)`, runID, event.Sequence, string(raw)); err != nil {
				return err
			}
			cursor = event.Sequence
			now.note(event)
		}
		return saveProgress(ctx, tx, runID, now)
	})
	return cursor, err
}

// Events returns one page of a run's activity after a cursor.
func (s *Store) Events(ctx context.Context, runID string, after int64) (runnerv1.RunEventPage, error) {
	page := runnerv1.RunEventPage{Cursor: after, Events: []json.RawMessage{}}
	rows, err := s.q().QueryContext(ctx, `SELECT sequence,body FROM run_activity_events WHERE run=? AND sequence>? ORDER BY sequence LIMIT 128`, runID, after)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var body string
		if err = rows.Scan(&page.Cursor, &body); err != nil {
			return page, err
		}
		page.Events = append(page.Events, json.RawMessage(body))
	}
	return page, rows.Err()
}
