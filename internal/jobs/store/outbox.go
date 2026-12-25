package jobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// orderedKinds are sent in order: a row waits while an earlier row of its job and kind is not
// delivered. A tracker hears of a job's milestones in the order they happened. So a late
// start never moves a job that merged back to In Progress.
var orderedKinds = []string{record.DeliverTracker}

// An empty key in outbound takes the effect's own place in the log as its key.
type outbound struct {
	effect  int
	kind    string
	key     string
	payload any
}

// A row's key comes from its job, the event's seq, its kind and the effect's place. So the
// same effect always has the same key.
func writeOutbox(ctx context.Context, tx transaction, jobID string, rows []outbound, now time.Time) error {
	if len(rows) == 0 {
		return nil
	}
	seq, err := tx.LastJobEventSeq(ctx, jobID)
	if err != nil {
		return err
	}
	stamped := database.Stamp(now)
	for _, row := range rows {
		payload, err := json.Marshal(row.payload)
		if err != nil {
			return fmt.Errorf("encode %s message: %w", row.kind, err)
		}
		key := row.key
		if key == "" {
			key = fmt.Sprintf("%s:%d:%s:%d", jobID, seq, row.kind, row.effect)
		}
		if err := tx.InsertOutbox(ctx, sqlitedb.InsertOutboxParams{
			JobID: jobID, Kind: row.kind, Key: key, Payload: string(payload), CreatedAt: stamped,
		}); err != nil {
			return err
		}
	}
	return nil
}

func notice(job record.Job, next jobs.Job, reason jobs.NotifyReason) record.Notice {
	notice := record.Notice{Reason: reason, JobID: job.ID, Title: job.Title, Repo: job.Repo, State: next.State, CreatedBy: job.CreatedBy}
	if next.State == jobs.Waiting && next.Gate != nil {
		notice.GateMessage = next.Gate.Message
	}
	return notice
}

// A tracker's job has the request key "<source>:<issue>" that the poller gave it.
func trackerMessage(ctx context.Context, q queries, job record.Job, milestone jobs.Milestone, pr int, text string) (*record.TrackerMessage, error) {
	if !record.FromTracker(job.Origin) || job.Origin != job.Source {
		return nil, nil
	}
	key, err := q.GetRequestKey(ctx, sqlitedb.GetRequestKeyParams{JobID: job.ID, Kind: record.EntryRequest})
	if err != nil {
		return nil, fmt.Errorf("find the issue of job %s: %w", job.ID, err)
	}
	issue, ok := strings.CutPrefix(key.String, job.Source+":")
	if !ok || issue == "" {
		return nil, nil
	}
	return &record.TrackerMessage{Source: job.Source, Issue: issue, Milestone: milestone, Repo: job.Repo, PR: pr, Text: text}, nil
}

// A row that ClaimDeliveries takes is not due again before now+hold. A worker that dies
// holding rows leaves them to the next claim after hold.
func (s *Store) ClaimDeliveries(ctx context.Context, kind string, now time.Time, hold time.Duration, limit int) ([]record.Delivery, error) {
	var inOrder int64
	if slices.Contains(orderedKinds, kind) {
		inOrder = 1
	}
	rows, err := s.pool.ClaimOutbox(ctx, sqlitedb.ClaimOutboxParams{
		ClaimedUntil: database.Stamp(now.Add(hold)), Kind: kind, Now: database.Stamp(now), Page: int64(limit),
		InOrder: inOrder,
	})
	if err != nil {
		return nil, err
	}
	deliveries := toDeliveries(rows)
	slices.SortFunc(deliveries, func(a, b record.Delivery) int { return int(a.ID - b.ID) })
	return deliveries, nil
}

func (s *Store) MarkDelivered(ctx context.Context, row record.Delivery) error {
	return s.settled(row, s.pool.MarkOutboxDelivered(ctx, sqlitedb.MarkOutboxDeliveredParams{DeliveredAt: some(database.Stamp(s.now())), ID: row.ID}))
}

// Like RetryDelivery, DropDelivery writes nothing once another worker claimed the row.
func (s *Store) DropDelivery(ctx context.Context, row record.Delivery, reason string) error {
	return s.settled(row, s.pool.DropOutbox(ctx, sqlitedb.DropOutboxParams{
		DroppedAt: some(database.Stamp(s.now())), LastError: reason, ID: row.ID, ClaimedUntil: database.Stamp(row.NextAttemptAt),
	}))
}

// RetryDelivery writes nothing once another worker claimed the row, so a worker whose claim
// ran out cannot cut the next claim short.
func (s *Store) RetryDelivery(ctx context.Context, row record.Delivery, failure string, next time.Time) error {
	return s.settled(row, s.pool.RetryOutbox(ctx, sqlitedb.RetryOutboxParams{
		LastError: failure, NextAttemptAt: database.Stamp(next), ID: row.ID, ClaimedUntil: database.Stamp(row.NextAttemptAt),
	}))
}

func (s *Store) settled(row record.Delivery, err error) error {
	if err == nil && s.onChange != nil {
		s.onChange(row.JobID, "")
	}
	return err
}

func (s *Store) Deliveries(ctx context.Context, jobID string) ([]record.Delivery, error) {
	rows, err := s.pool.ListJobOutbox(ctx, jobID)
	if err != nil {
		return nil, err
	}
	return toDeliveries(rows), nil
}

func toDeliveries(rows []sqlitedb.Outbox) []record.Delivery {
	deliveries := make([]record.Delivery, len(rows))
	for i, row := range rows {
		deliveries[i] = record.Delivery{
			ID: row.ID, JobID: row.JobID, Kind: row.Kind, Key: row.Key, Payload: json.RawMessage(row.Payload),
			Attempts: int(row.Attempts), LastError: row.LastError,
			CreatedAt: *database.ParseTime(some(row.CreatedAt)), NextAttemptAt: *database.ParseTime(some(row.NextAttemptAt)),
			DeliveredAt: database.ParseTime(row.DeliveredAt),
		}
	}
	return deliveries
}

func (s *Store) OutboxBacklog(ctx context.Context, now time.Time) ([]record.Backlog, error) {
	rows, err := s.pool.GetOutboxBacklog(ctx, database.Stamp(now))
	if err != nil {
		return nil, err
	}
	backlog := make([]record.Backlog, len(rows))
	for i, row := range rows {
		backlog[i] = record.Backlog{Kind: row.Kind, Undelivered: int(row.Undelivered)}
		if row.OldestDue != "" {
			backlog[i].OldestDue = database.ParseTime(some(row.OldestDue))
		}
	}
	return backlog, nil
}
