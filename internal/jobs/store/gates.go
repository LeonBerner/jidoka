package jobstore

import (
	"context"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// head is the commit on the forge that the approval covers.
// ApproveGate and SendBackGate refuse with jobs.ErrStale when CheckpointRun is
// set and is not the run that paused at the gate.
func (s *Store) ApproveGate(ctx context.Context, jobID string, event jobs.GateApproved) (Job, error) {
	event.By, event.Reason, event.NextStep = strings.TrimSpace(event.By), strings.TrimSpace(event.Reason), strings.TrimSpace(event.NextStep)
	if event.NextStep == "" {
		return Job{}, ErrInvalidResumeStep
	}
	return s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
		var err error
		event.CheckpointRun, err = judgedRun(ctx, tx, job, event.CheckpointRun, job.State == jobs.Waiting)
		return event, err
	})
}

func (s *Store) SendBackGate(ctx context.Context, jobID string, event jobs.GateSentBack) (Job, error) {
	event.By, event.Message, event.ToStep = strings.TrimSpace(event.By), strings.TrimSpace(event.Message), strings.TrimSpace(event.ToStep)
	if event.ToStep == "" {
		return Job{}, ErrInvalidResumeStep
	}
	return s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
		var err error
		event.CheckpointRun, err = judgedRun(ctx, tx, job, event.CheckpointRun, job.State == jobs.Waiting)
		return event, err
	})
}

func (s *Store) DenyGate(ctx context.Context, jobID, by, reason string) (Job, error) {
	event := jobs.GateDenied{By: strings.TrimSpace(by), Reason: strings.TrimSpace(reason)}
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, Job) (jobs.Event, error) { return event, nil })
}

func (s *Store) ExpireGate(ctx context.Context, jobID string, now time.Time) (Job, bool, error) {
	return s.applyAt(ctx, jobID, jobs.GateTimedOut{}, now)
}
