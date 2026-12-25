package jobstore

import (
	"context"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

// Set Observe before the store is used, because it does not synchronise.
func (s *Store) Observe(observer record.Observer) { s.observer = observer }

func (s *Store) runEnded(ctx context.Context, tx transaction, job record.Job, runID string, stages []runnerv1.StageResult) error {
	observer := s.observer
	if observer == nil {
		return nil
	}
	run, err := getRun(ctx, tx, runID)
	if err != nil {
		return err
	}
	tx.after(func() { observer.RunEnded(job, run, stages) })
	return nil
}

func (s *Store) moved(tx transaction, job record.Job, next jobs.Job, now time.Time) {
	if observer := s.observer; observer != nil {
		tx.after(func() { observer.Moved(job, next, now) })
	}
}

func (t transaction) after(do func()) { *t.committed = append(*t.committed, do) }
