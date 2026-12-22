package jobstore

import (
	"context"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// head is the commit on the forge that the approval covers.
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

// SendBackGate refuses with jobs.ErrStale when CheckpointRun is set and is not
// the run that paused at the gate. The comments are then about another change.
func (s *Store) SendBackGate(ctx context.Context, jobID string, event jobs.GateSentBack) (Job, error) {
	event.By, event.Message, event.ToStep = strings.TrimSpace(event.By), strings.TrimSpace(event.Message), strings.TrimSpace(event.ToStep)
	if event.ToStep == "" {
		return Job{}, ErrInvalidResumeStep
	}
	read := event.CheckpointRun
	return s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
		var err error
		event.CheckpointRun, err = s.resumableRun(ctx, tx, jobID)
		if err == nil && job.State == jobs.Waiting && read != "" && read != event.CheckpointRun {
			err = jobs.ErrStale
		}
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
