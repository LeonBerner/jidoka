package jobstore

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

type Entry struct {
	ID            int64     `json:"id"`
	JobID         string    `json:"job_id"`
	Kind          string    `json:"kind"`
	Author        string    `json:"author"`
	Body          string    `json:"body"`
	CreatedAt     time.Time `json:"created_at"`
	ConsumedByRun string    `json:"consumed_by_run,omitempty"`
}

// Input is new text for an existing job. SourceKey makes it idempotent.
type Input struct {
	Kind      string
	Author    string
	Body      string
	SourceKey string
}

func loadEntries(ctx context.Context, q queries, jobID string) ([]Entry, error) {
	rows, err := q.ListJobEntries(ctx, jobID)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, Entry{
			ID:            row.ID,
			JobID:         row.JobID,
			Kind:          row.Kind,
			Author:        row.Author,
			Body:          row.Body,
			CreatedAt:     *database.ParseTime(some(row.CreatedAt)),
			ConsumedByRun: row.ConsumedByRun.String,
		})
	}
	return entries, nil
}

// Entries lists a job's log, oldest first.
func (s *Store) Entries(ctx context.Context, jobID string) ([]Entry, error) {
	return loadEntries(ctx, s.pool, jobID)
}

// Request is what a person first asked a job to do: the first request in its
// log that says something, or its title when there is none or the log cannot
// be read.
func (s *Store) Request(ctx context.Context, job Job) string {
	entries, err := s.Entries(ctx, job.ID)
	if err == nil {
		for _, entry := range entries {
			if entry.Kind == EntryRequest && strings.TrimSpace(entry.Body) != "" {
				return entry.Body
			}
		}
	}
	return job.Title
}

// insertEntry adds an entry to a job's log. An empty sourceKey stores none.
func insertEntry(ctx context.Context, q queries, jobID, kind, author, body, sourceKey string, now time.Time) error {
	return q.InsertEntry(ctx, sqlitedb.InsertEntryParams{
		JobID: jobID, Kind: kind, Author: author, Body: body, SourceKey: orNull(sourceKey), CreatedAt: database.Stamp(now),
	})
}

// LatestMessage returns the newest thing Jidoka said on a job.
func (s *Store) LatestMessage(ctx context.Context, jobID string) (string, error) {
	return s.latestEntry(ctx, jobID, EntryMessage)
}

// latestEntry returns the text of the newest entry of a kind in a job's log,
// or empty when it has none.
func (s *Store) latestEntry(ctx context.Context, jobID, kind string) (string, error) {
	body, err := s.pool.GetLatestEntryBody(ctx, sqlitedb.GetLatestEntryBodyParams{JobID: jobID, Kind: kind})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return body, err
}

// TurnsSinceHuman counts agent runs since the last input entry (human input or
// automatic PR Steward requeue). Input not yet given to a run means none have
// happened since.
func (s *Store) TurnsSinceHuman(ctx context.Context, jobID string) (int, error) {
	consumed, err := s.pool.GetLatestInput(ctx, sqlitedb.GetLatestInputParams{JobID: jobID, Request: EntryRequest, Comment: EntryComment, Review: EntryReview, Ci: EntryCI})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil || !consumed.Valid {
		return 0, err
	}
	return s.runs.AgentRunsSince(ctx, jobID, consumed.String)
}

// LastReport returns the text of the job's newest agent report.
func (s *Store) LastReport(ctx context.Context, jobID string) (string, error) {
	return s.latestEntry(ctx, jobID, EntryReport)
}
