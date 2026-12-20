package jobstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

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

func (s *Store) SetCursor(ctx context.Context, source, repo string, value time.Time) error {
	return s.pool.SetCursor(ctx, sqlitedb.SetCursorParams{Source: source, Repo: repo, Cursor: database.Stamp(value)})
}

// SeeLabels gives the zero time to a label that the scope never saw before, and
// to one whose name did not change.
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

func parseNamedAt(stamp string) time.Time {
	parsed, _ := time.Parse(time.RFC3339Nano, stamp)
	return parsed
}
