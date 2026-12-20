package jobstore

import (
	"context"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// Observer is told what the store committed, once the transaction that wrote
// it commits. So a report the store refuses, such as a runner's second report
// of a run, tells it nothing. A crash between the commit and the call loses
// that one call: the database stays the source of exact figures. Its methods
// run on the committing goroutine, so they must return quickly.
type Observer interface {
	// RunEnded is a run a runner held that ended, as the store finished it. It
	// has the steps its runner reported, and none for a run whose lease ran out.
	RunEnded(job Job, run runstore.Run, stages []runnerv1.StageResult)
	// Moved is a job's move from job to next, at now.
	Moved(job Job, next jobs.Job, now time.Time)
}

// Observe has the store tell observer what it commits. Set it before the store
// is used, because it does not synchronise. A store with no observer reads nothing to
// tell one.
func (s *Store) Observe(observer Observer) { s.observer = observer }

// runEnded tells the observer about a run that ended in tx, once tx commits. It
// reads the run as tx finished it.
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

// moved tells the observer about a job's move, once tx commits.
func (s *Store) moved(tx transaction, job Job, next jobs.Job, now time.Time) {
	if observer := s.observer; observer != nil {
		tx.after(func() { observer.Moved(job, next, now) })
	}
}

// after runs do once the transaction commits.
func (t transaction) after(do func()) { *t.committed = append(*t.committed, do) }
