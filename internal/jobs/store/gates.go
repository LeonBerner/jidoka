package jobstore

import (
	"context"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// ApproveGate approves a job waiting at a human approval gate. The job
// works again, resuming at nextStep from the checkpoint its last run saved.
// It returns jobs.ErrNotWaiting when the job is not waiting,
// ErrInvalidResumeStep when nextStep is empty, or jobs.ErrNoCheckpoint when no
// resumable checkpoint exists. head is the commit the job's branch has on the
// forge, which the approval covers.
func (s *Store) ApproveGate(ctx context.Context, jobID, by, reason, nextStep, head string) (Job, error) {
	nextStep = strings.TrimSpace(nextStep)
	if nextStep == "" {
		return Job{}, ErrInvalidResumeStep
	}
	event := jobs.GateApproved{By: strings.TrimSpace(by), Reason: strings.TrimSpace(reason), NextStep: nextStep, Head: head}
	return s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
		var err error
		event.CheckpointRun, err = s.resumableRun(ctx, tx, jobID)
		return event, err
	})
}

// DenyGate denies a job waiting at a human approval gate, which cancels it.
func (s *Store) DenyGate(ctx context.Context, jobID, by, reason string) (Job, error) {
	event := jobs.GateDenied{By: strings.TrimSpace(by), Reason: strings.TrimSpace(reason)}
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, Job) (jobs.Event, error) { return event, nil })
}

// ExpireGate cancels a job whose gate timed out by now. It returns the job as
// it now stands, and false when the job is not waiting at a gate that timed out.
func (s *Store) ExpireGate(ctx context.Context, jobID string, now time.Time) (Job, bool, error) {
	return s.applyAt(ctx, jobID, jobs.GateTimedOut{}, now)
}
