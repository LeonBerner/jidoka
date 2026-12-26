package jobstore

import (
	"context"
	"strings"
	"time"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

// head is the commit on the forge that the approval covers.
// ApproveGate and SendBackGate refuse with jobs.ErrStale when CheckpointRun is
// set and is not the run that paused at the gate.
func (s *Store) ApproveGate(ctx context.Context, jobID string, event jobs.GateApproved) (record.Job, error) {
	event.By, event.Reason, event.NextStep = strings.TrimSpace(event.By), strings.TrimSpace(event.Reason), strings.TrimSpace(event.NextStep)
	if event.NextStep == "" {
		return record.Job{}, record.ErrInvalidResumeStep
	}
	return s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job record.Job) (jobs.Event, error) {
		var err error
		event.CheckpointRun, err = judgedRun(ctx, tx, job, event.CheckpointRun, job.State == jobs.Waiting)
		return event, err
	})
}

func (s *Store) SendBackGate(ctx context.Context, jobID string, event jobs.GateSentBack) (record.Job, error) {
	event.By, event.Message, event.ToStep = strings.TrimSpace(event.By), strings.TrimSpace(event.Message), strings.TrimSpace(event.ToStep)
	if event.ToStep == "" {
		return record.Job{}, record.ErrInvalidResumeStep
	}
	return s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job record.Job) (jobs.Event, error) {
		var err error
		event.CheckpointRun, err = judgedRun(ctx, tx, job, event.CheckpointRun, job.State == jobs.Waiting)
		return event, err
	})
}

func (s *Store) DenyGate(ctx context.Context, jobID string, event jobs.GateDenied) (record.Job, error) {
	event.By, event.Reason = strings.TrimSpace(event.By), strings.TrimSpace(event.Reason)
	return s.applyLocked(ctx, jobID, s.now(), func(transaction, record.Job) (jobs.Event, error) { return event, nil })
}

func (s *Store) ExpireGate(ctx context.Context, jobID string, now time.Time) (record.Job, bool, error) {
	return s.applyAt(ctx, jobID, jobs.GateTimedOut{}, now)
}
