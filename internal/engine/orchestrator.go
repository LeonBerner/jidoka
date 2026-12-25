package engine

import (
	"cmp"
	"context"
	"fmt"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

func (e *Engine) Start(ctx context.Context, job jobstore.NewJob) (jobstore.Job, bool, error) {
	if err := e.mayStart(ctx, job); err != nil {
		return jobstore.Job{}, false, err
	}
	return e.Store.CreateJob(ctx, job)
}

func (e *Engine) Signal(ctx context.Context, jobID string, signal orchestrator.Signal) (jobstore.Job, error) {
	may := func(actsFor jobs.ActsFor, action string) error { return e.maySignal(ctx, jobID, actsFor, action) }
	switch s := signal.(type) {
	case orchestrator.ApproveGate:
		if err := may(s.ActsFor, "approve a gate"); err != nil {
			return jobstore.Job{}, err
		}
		judged, err := e.judge(ctx, jobID)
		if err != nil {
			return jobstore.Job{}, err
		}
		next, err := judged.stepAfterGate()
		if err != nil {
			return jobstore.Job{}, err
		}
		head, err := e.headOnForge(ctx, jobID)
		if err != nil {
			return jobstore.Job{}, err
		}
		return e.Store.ApproveGate(ctx, jobID, jobs.GateApproved{By: s.By, Reason: s.Reason, NextStep: next, CheckpointRun: judged.run, Head: head})
	case orchestrator.DenyGate:
		if err := may(s.ActsFor, "deny a gate"); err != nil {
			return jobstore.Job{}, err
		}
		return e.Store.DenyGate(ctx, jobID, s.By, s.Reason)
	case orchestrator.SendBackGate:
		if err := may(s.ActsFor, "send a job back from a gate"); err != nil {
			return jobstore.Job{}, err
		}
		judged, err := e.judge(ctx, jobID)
		if err != nil {
			return jobstore.Job{}, err
		}
		to, err := judged.stepToSendBack()
		if err != nil {
			return jobstore.Job{}, err
		}
		return e.Store.SendBackGate(ctx, jobID, jobs.GateSentBack{By: s.By, Message: s.Message, Comments: s.Comments, ToStep: to, CheckpointRun: cmp.Or(s.CheckpointRun, judged.run)})
	case orchestrator.Rerun:
		if err := may(s.ActsFor, "run a job again"); err != nil {
			return jobstore.Job{}, err
		}
		again := jobstore.Again{FromStep: s.FromStep, AllowHeldPush: s.AllowHeldPush, Budget: s.Budget}
		if s.FromStep != "" {
			judged, err := e.judge(ctx, jobID)
			if err != nil {
				return jobstore.Job{}, err
			}
			if err := judged.mayResume(s.FromStep); err != nil {
				return jobstore.Job{}, err
			}
			again.CheckpointRun = judged.run
		}
		return e.Store.RunAgain(ctx, jobID, s.By, s.ActsFor, again)
	case orchestrator.Reply:
		if err := may(s.ActsFor, "take a reply to a job"); err != nil {
			return jobstore.Job{}, err
		}
		return e.Store.Reply(ctx, jobID, s.By, s.ActsFor, s.Comments)
	case orchestrator.Merged:
		return e.Store.RecordMerge(ctx, jobID, s.By, s.User, s.Login, s.Number, s.Head)
	case orchestrator.MergeSent:
		return e.Store.RecordMergeSent(ctx, jobID, s.By, s.User, s.Login, s.Number, s.Head)
	}
	return jobstore.Job{}, fmt.Errorf("unknown signal %T", signal)
}

// Heartbeat tells the cancelled job's runner to stop the run. Cancel asks
// Access nothing, so the caller checks who cancels.
func (e *Engine) Cancel(ctx context.Context, jobID, by string) (jobstore.Job, error) {
	return e.Store.Cancel(ctx, jobID, by)
}
