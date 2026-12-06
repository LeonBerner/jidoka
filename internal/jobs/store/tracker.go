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

// Outbound is one message waiting to be posted.
type Outbound struct {
	EntryID int64
	Repo    string
	Number  int
	Body    string
}

// UnpostedMessages lists messages to post on GitHub, oldest first. Only jobs
// that came from an issue post comments to GitHub.
func (s *Store) UnpostedMessages(ctx context.Context) ([]Outbound, error) {
	rows, err := s.pool.ListUnpostedMessages(ctx, EntryMessage)
	if err != nil {
		return nil, err
	}
	messages := make([]Outbound, 0, len(rows))
	for _, row := range rows {
		messages = append(messages, Outbound{EntryID: row.ID, Repo: row.Repo, Number: int(row.IssueNumber.Int64), Body: row.Body})
	}
	return messages, nil
}

// MarkPosted records that a message reached GitHub.
func (s *Store) MarkPosted(ctx context.Context, entryID int64) error {
	return s.pool.MarkPosted(ctx, sqlitedb.MarkPostedParams{PostedAt: some(database.Stamp(s.now())), ID: entryID})
}
