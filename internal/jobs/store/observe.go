package jobstore

import (
	"context"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// A crash between the commit and a call to Observer loses that one call: the
// database stays the source of exact figures. Its methods run on the committing
// goroutine, so they must return quickly.
type Observer interface {
	// RunEnded has no steps for a run whose lease ran out.
	RunEnded(job Job, run runstore.Run, stages []runnerv1.StageResult)
	Moved(job Job, next jobs.Job, now time.Time)
}

// Set Observe before the store is used, because it does not synchronise.
func (s *Store) Observe(observer Observer) { s.observer = observer }

func (s *Store) runEnded(ctx context.Context, tx transaction, job Job, runID string, stages []runnerv1.StageResult) error {
	observer := s.observer
	if observer == nil {
		return nil
	}
	run, err := s.runs.GetTx(ctx, tx.Tx, runID)
	if err != nil {
		return err
	}
	tx.after(func() { observer.RunEnded(job, run, stages) })
	return nil
}

func (s *Store) moved(tx transaction, job Job, next jobs.Job, now time.Time) {
	if observer := s.observer; observer != nil {
		tx.after(func() { observer.Moved(job, next, now) })
	}
}

func (t transaction) after(do func()) { *t.committed = append(*t.committed, do) }
