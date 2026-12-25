package jobstore

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

func loadEntries(ctx context.Context, q queries, jobID string) ([]record.Entry, error) {
	rows, err := q.ListJobEntries(ctx, jobID)
	if err != nil {
		return nil, err
	}
	entries := make([]record.Entry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, record.Entry{
			ID:            row.ID,
			JobID:         row.JobID,
			Kind:          row.Kind,
			Author:        row.Author,
			Body:          row.Body,
			CreatedAt:     *database.ParseTime(some(row.CreatedAt)),
			ConsumedByRun: row.ConsumedByRun.String,
			SourceKey:     row.SourceKey.String,
		})
	}
	return entries, nil
}

func (s *Store) Entries(ctx context.Context, jobID string) ([]record.Entry, error) {
	return loadEntries(ctx, s.pool, jobID)
}

func (s *Store) Request(ctx context.Context, job record.Job) string {
	entries, err := s.Entries(ctx, job.ID)
	if err == nil {
		for _, entry := range entries {
			if entry.Kind == record.EntryRequest && strings.TrimSpace(entry.Body) != "" {
				return entry.Body
			}
		}
	}
	return job.Title
}

func insertEntry(ctx context.Context, q queries, jobID, kind, author, body, sourceKey string, now time.Time) error {
	return q.InsertEntry(ctx, sqlitedb.InsertEntryParams{
		JobID: jobID, Kind: kind, Author: author, Body: body, SourceKey: orNull(sourceKey), CreatedAt: database.Stamp(now),
	})
}

func (s *Store) LatestMessage(ctx context.Context, jobID string) (string, error) {
	body, err := s.pool.GetLatestEntryBody(ctx, sqlitedb.GetLatestEntryBodyParams{JobID: jobID, Kind: record.EntryMessage})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return body, err
}
