package jobstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// PendingTrigger is a durable trigger or on_merge child-job intent recorded in
// the same database transaction as the parent state transition. The leader
// drains undelivered rows idempotently until each child job is created.
type PendingTrigger struct {
	ID          int64             `json:"-"`
	SourceKey   string            `json:"source_key"`
	ParentJobID string            `json:"parent_job_id"`
	Pipeline    string            `json:"pipeline"`
	Repo        string            `json:"repo"`
	Prompt      string            `json:"prompt"`
	Vars        map[string]string `json:"vars,omitempty"`
	MergeSHA    string            `json:"merge_sha,omitempty"`
	SourceURL   string            `json:"source_url,omitempty"`
	CreatedBy   string            `json:"created_by,omitempty"`
	CreatedAt   time.Time         `json:"-"`
}

func insertPendingTriggers(ctx context.Context, q queries, triggers []PendingTrigger, now time.Time) error {
	if len(triggers) == 0 {
		return nil
	}
	stamped := database.Stamp(now)
	for _, trigger := range triggers {
		if trigger.SourceKey == "" || trigger.Pipeline == "" {
			return fmt.Errorf("pending trigger requires source_key and pipeline")
		}
		encodedVars, err := encodeVars(trigger.Vars)
		if err != nil {
			return err
		}
		if err := q.InsertPendingTrigger(ctx, sqlitedb.InsertPendingTriggerParams{
			SourceKey:   trigger.SourceKey,
			ParentJobID: trigger.ParentJobID,
			Pipeline:    trigger.Pipeline,
			Repo:        trigger.Repo,
			Prompt:      trigger.Prompt,
			Vars:        encodedVars,
			MergeSha:    trigger.MergeSHA,
			SourceUrl:   trigger.SourceURL,
			CreatedBy:   trigger.CreatedBy,
			CreatedAt:   stamped,
		}); err != nil {
			return err
		}
	}
	return nil
}

func toPendingTriggers(rows []sqlitedb.PendingTrigger, err error) ([]PendingTrigger, error) {
	if err != nil {
		return nil, err
	}
	items := make([]PendingTrigger, 0, len(rows))
	for _, row := range rows {
		vars, err := decodeVars(row.Vars)
		if err != nil {
			return nil, err
		}
		item := PendingTrigger{
			ID:          row.ID,
			SourceKey:   row.SourceKey,
			ParentJobID: row.ParentJobID,
			Pipeline:    row.Pipeline,
			Repo:        row.Repo,
			Prompt:      row.Prompt,
			Vars:        vars,
			MergeSHA:    row.MergeSha,
			SourceURL:   row.SourceUrl,
			CreatedBy:   row.CreatedBy,
		}
		if parsed := database.ParseTime(some(row.CreatedAt)); parsed != nil {
			item.CreatedAt = *parsed
		}
		items = append(items, item)
	}
	return items, nil
}

// PendingTriggers lists all undelivered trigger and on_merge intents, oldest first.
func (s *Store) PendingTriggers(ctx context.Context) ([]PendingTrigger, error) {
	return toPendingTriggers(s.pool.ListPendingTriggers(ctx))
}

// PendingTriggersForParent lists undelivered trigger and on_merge intents for
// one parent job, oldest first.
func (s *Store) PendingTriggersForParent(ctx context.Context, parentJobID string) ([]PendingTrigger, error) {
	if parentJobID == "" {
		return []PendingTrigger{}, nil
	}
	return toPendingTriggers(s.pool.ListParentPendingTriggers(ctx, parentJobID))
}

// MarkTriggerDelivered records that a pending trigger intent has been delivered
// (or permanently dropped) so it is not retried again.
func (s *Store) MarkTriggerDelivered(ctx context.Context, sourceKey string) error {
	if sourceKey == "" {
		return errors.New("source key is required")
	}
	return s.pool.MarkTriggerDelivered(ctx, sqlitedb.MarkTriggerDeliveredParams{DeliveredAt: some(database.Stamp(s.now())), SourceKey: sourceKey})
}
