package engine

import (
	"context"
	"fmt"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

// Start records the job, unless the forge does not let whoever it acts for
// write to its repository. Durable.Start then wakes its workflow.
func (e *Engine) Start(ctx context.Context, job jobstore.NewJob) (jobstore.Job, bool, error) {
	if err := e.mayStart(ctx, job); err != nil {
		return jobstore.Job{}, false, err
	}
	return e.Store.CreateJob(ctx, job)
}

// Signal records what a person or a tracker decided, unless the forge does not
// let them write to the job's repository. Durable.Signal then wakes the job's
// workflow, which queues the run it asks for.
func (e *Engine) Signal(ctx context.Context, jobID string, signal orchestrator.Signal) (jobstore.Job, error) {
	may := func(actsFor jobs.ActsFor, action string) error { return e.maySignal(ctx, jobID, actsFor, action) }
	switch s := signal.(type) {
	case orchestrator.ApproveGate:
		if err := may(s.ActsFor, "approve a gate"); err != nil {
			return jobstore.Job{}, err
		}
		head, err := e.headOnForge(ctx, jobID)
		if err != nil {
			return jobstore.Job{}, err
		}
		return e.Store.ApproveGate(ctx, jobID, s.By, s.Reason, s.NextStep, head)
	case orchestrator.DenyGate:
		if err := may(s.ActsFor, "deny a gate"); err != nil {
			return jobstore.Job{}, err
		}
		return e.Store.DenyGate(ctx, jobID, s.By, s.Reason)
	case orchestrator.Rerun:
		if err := may(s.ActsFor, "run a job again"); err != nil {
			return jobstore.Job{}, err
		}
		if s.AllowHeldPush {
			return e.Store.AllowHeldPush(ctx, jobID, s.By, s.ActsFor, s.FromStep)
		}
		if s.FromStep == "" {
			return e.Store.Rerun(ctx, jobID, s.By, s.ActsFor)
		}
		return e.Store.RerunFromStep(ctx, jobID, s.By, s.ActsFor, s.FromStep)
	case orchestrator.Reply:
		if err := may(s.ActsFor, "take a reply to a job"); err != nil {
			return jobstore.Job{}, err
		}
		return e.Store.Reply(ctx, jobID, s.By, s.ActsFor, s.Comments)
	case orchestrator.Merged:
		return e.Store.RecordMerge(ctx, jobID, s.By, s.User, s.Number, s.Head)
	}
	return jobstore.Job{}, fmt.Errorf("unknown signal %T", signal)
}

// Cancel records that the job ended. Heartbeat tells its runner to stop the run.
func (e *Engine) Cancel(ctx context.Context, jobID, by string) (jobstore.Job, error) {
	return e.Store.Cancel(ctx, jobID, by)
}
