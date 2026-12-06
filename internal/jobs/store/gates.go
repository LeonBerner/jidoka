package jobstore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// ApproveGate approves a job waiting at a human approval gate. The job
// works again, resuming at nextStep from the checkpoint its last run saved.
// It returns jobs.ErrNotWaiting when the job is not waiting,
// ErrInvalidResumeStep when nextStep is empty, or jobs.ErrNoCheckpoint when no
// resumable checkpoint exists.
func (s *Store) ApproveGate(ctx context.Context, jobID, by, reason, nextStep string) (Job, error) {
	nextStep = strings.TrimSpace(nextStep)
	if nextStep == "" {
		return Job{}, ErrInvalidResumeStep
	}
	event := jobs.GateApproved{By: strings.TrimSpace(by), Reason: strings.TrimSpace(reason), NextStep: nextStep}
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

// ExpireGates cancels every waiting job whose gate timed out by now.
func (s *Store) ExpireGates(ctx context.Context, now time.Time) ([]Job, error) {
	if now.IsZero() {
		now = s.now()
	}
	ids, err := s.pool.ListTimedOutGateJobs(ctx, sqlitedb.ListTimedOutGateJobsParams{State: string(jobs.Waiting), Now: database.Stamp(now)})
	if err != nil {
		return nil, err
	}

	var expired []Job
	for _, id := range ids {
		job, applied, err := s.applyAt(ctx, id, jobs.GateTimedOut{}, now)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return expired, err
		}
		if applied {
			expired = append(expired, job)
		}
	}
	return expired, nil
}
