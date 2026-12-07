package engine

import (
	"context"
	"fmt"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

var _ orchestrator.Orchestrator = (*Engine)(nil)

// Start records the job. Tick queues its first run.
func (e *Engine) Start(ctx context.Context, job jobstore.NewJob) (jobstore.Job, bool, error) {
	return e.Store.CreateJob(ctx, job)
}

// Signal records what a person or a tracker decided. Tick queues the run it asks for.
func (e *Engine) Signal(ctx context.Context, jobID string, signal orchestrator.Signal) (jobstore.Job, error) {
	switch s := signal.(type) {
	case orchestrator.ApproveGate:
		return e.Store.ApproveGate(ctx, jobID, s.By, s.Reason, s.NextStep)
	case orchestrator.DenyGate:
		return e.Store.DenyGate(ctx, jobID, s.By, s.Reason)
	case orchestrator.Rerun:
		if s.FromStep == "" {
			return e.Store.Rerun(ctx, jobID, s.By)
		}
		return e.Store.RerunFromStep(ctx, jobID, s.By, s.FromStep)
	case orchestrator.Reply:
		return e.Store.Reply(ctx, jobID, s.By, s.Comments)
	}
	return jobstore.Job{}, fmt.Errorf("unknown signal %T", signal)
}

// Cancel records that the job ended. Heartbeat tells its runner to stop the run.
func (e *Engine) Cancel(ctx context.Context, jobID, by string) (jobstore.Job, error) {
	return e.Store.Cancel(ctx, jobID, by)
}
