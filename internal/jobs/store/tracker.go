package jobstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// Cursor returns a source's stored position. The bool is false on first use.
func (s *Store) Cursor(ctx context.Context, source, repo string) (time.Time, bool, error) {
	value, err := s.pool.GetCursor(ctx, sqlitedb.GetCursorParams{Source: source, Repo: repo})
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	return parsed, err == nil, err
}

// SetCursor stores a source's position.
func (s *Store) SetCursor(ctx context.Context, source, repo string, value time.Time) error {
	return s.pool.SetCursor(ctx, sqlitedb.SetCursorParams{Source: source, Repo: repo, Cursor: database.Stamp(value)})
}

// SeeLabels records the names a tracker scope's labels have now, by label ID,
// and returns when each took its name. A label the scope has not seen before
// gets the zero time, as does one whose name has not changed since. A label
// seen under another name before took this one now.
func (s *Store) SeeLabels(ctx context.Context, scope string, names map[string]string, now time.Time) (map[string]time.Time, error) {
	namedAt := make(map[string]time.Time, len(names))
	err := s.inTx(ctx, func(tx transaction) error {
		rows, err := tx.ListTrackerLabelNames(ctx, scope)
		if err != nil {
			return err
		}
		known := make(map[string]sqlitedb.ListTrackerLabelNamesRow, len(rows))
		for _, row := range rows {
			known[row.LabelID] = row
		}
		for id, name := range names {
			row, seen := known[id]
			stamp := row.NamedAt
			if seen && row.Name == name {
				namedAt[id] = parseNamedAt(stamp)
				continue
			}
			if seen {
				stamp = database.Stamp(now)
			}
			if err := tx.SetTrackerLabelName(ctx, sqlitedb.SetTrackerLabelNameParams{Scope: scope, LabelID: id, Name: name, NamedAt: stamp}); err != nil {
				return err
			}
			namedAt[id] = parseNamedAt(stamp)
		}
		return nil
	})
	return namedAt, err
}

// parseNamedAt reads a stored named_at, which is empty for a label that has
// had its name since it was first seen.
func parseNamedAt(stamp string) time.Time {
	parsed, _ := time.Parse(time.RFC3339Nano, stamp)
	return parsed
}
