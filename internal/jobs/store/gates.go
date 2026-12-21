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

func (s *Store) DenyGate(ctx context.Context, jobID, by, reason string) (Job, error) {
	event := jobs.GateDenied{By: strings.TrimSpace(by), Reason: strings.TrimSpace(reason)}
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, Job) (jobs.Event, error) { return event, nil })
}

func (s *Store) ExpireGate(ctx context.Context, jobID string, now time.Time) (Job, bool, error) {
	return s.applyAt(ctx, jobID, jobs.GateTimedOut{}, now)
}
