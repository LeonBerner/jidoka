package engine

import (
	"context"
	"fmt"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

// Start records the job. Durable.Start then wakes its workflow.
func (e *Engine) Start(ctx context.Context, job jobstore.NewJob) (jobstore.Job, bool, error) {
	return e.Store.CreateJob(ctx, job)
}

// Signal records what a person or a tracker decided. Durable.Signal then wakes
// the job's workflow, which queues the run it asks for.
func (e *Engine) Signal(ctx context.Context, jobID string, signal orchestrator.Signal) (jobstore.Job, error) {
	switch s := signal.(type) {
	case orchestrator.ApproveGate:
		return e.Store.ApproveGate(ctx, jobID, s.By, s.Reason, s.NextStep)
	case orchestrator.DenyGate:
		return e.Store.DenyGate(ctx, jobID, s.By, s.Reason)
	case orchestrator.Rerun:
		if s.AllowHeldPush {
			return e.Store.AllowHeldPush(ctx, jobID, s.By, s.FromStep)
		}
		if s.FromStep == "" {
			return e.Store.Rerun(ctx, jobID, s.By)
		}
		return e.Store.RerunFromStep(ctx, jobID, s.By, s.FromStep)
	case orchestrator.Reply:
		return e.Store.Reply(ctx, jobID, s.By, s.Comments)
	case orchestrator.Merged:
		return e.Store.RecordMerge(ctx, jobID, s.By, s.User, s.Number, s.Head)
	}
	return jobstore.Job{}, fmt.Errorf("unknown signal %T", signal)
}

// Cancel records that the job ended. Heartbeat tells its runner to stop the run.
func (e *Engine) Cancel(ctx context.Context, jobID, by string) (jobstore.Job, error) {
	return e.Store.Cancel(ctx, jobID, by)
}
