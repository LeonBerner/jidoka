package jobstore

import (
	"context"
	"fmt"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// Again is how a person runs a job again.
type Again struct {
	// FromStep is the step to resume from, in the workspace the job's latest
	// failed run saved there. Empty runs the whole pipeline again.
	FromStep string
	// AllowHeldPush lets the run push what the push guard held at FromStep.
	AllowHeldPush bool
	// Budget is the job's budget from now on, in place of its pipeline's. Nil
	// keeps the budget the job has.
	Budget *runnerv1.Budget
}

// RunAgain works on any job with nothing running: done, failed, cancelled, or
// with its pull request open. A cancelled run that did not stop yet still
// counts as running. The request is logged as a comment from by, so the next
// run sees it. The job acts for actsFor, who by is, from then on. An empty
// actsFor leaves who it acts for as it is.
//
// With a FromStep the job resumes from that step using the checkpoint saved by
// its latest failed run. It returns jobs.ErrNoCheckpoint when the latest run
// has no saved checkpoint, or jobs.ErrStillWorking when a run is still active.
// With AllowHeldPush it returns jobs.ErrNoHeldPush when no push was held at
// that step.
func (s *Store) RunAgain(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, again Again) (Job, error) {
	again.FromStep = strings.TrimSpace(again.FromStep)
	if again.FromStep == "" && again.AllowHeldPush {
		return Job{}, ErrInvalidResumeStep
	}
	if again.Budget != nil {
		if err := again.Budget.Validate(); err != nil {
			return Job{}, fmt.Errorf("%w: %w", ErrInvalidBudget, err)
		}
	}
	body := "Run the job again."
	switch {
	case again.AllowHeldPush:
		body = fmt.Sprintf("Retry from step %s and allow the held push.", again.FromStep)
	case again.FromStep != "":
		body = fmt.Sprintf("Retry from step %s.", again.FromStep)
	}
	if again.Budget != nil {
		body += " Budget: " + again.Budget.String() + "."
	}
	return s.runAgain(ctx, jobID, jobs.RunAgain{
		By: by, ActsFor: actsFor, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: body}},
		FromStep: again.FromStep, AllowHeldPush: again.AllowHeldPush, Budget: again.Budget,
	})
}

// Rerun is RunAgain for the whole pipeline.
func (s *Store) Rerun(ctx context.Context, jobID, by string, actsFor jobs.ActsFor) (Job, error) {
	return s.RunAgain(ctx, jobID, by, actsFor, Again{})
}

// RerunFromStep is RunAgain from fromStep, which must not be empty.
func (s *Store) RerunFromStep(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, fromStep string) (Job, error) {
	if strings.TrimSpace(fromStep) == "" {
		return Job{}, ErrInvalidResumeStep
	}
	return s.RunAgain(ctx, jobID, by, actsFor, Again{FromStep: fromStep})
}

// AllowHeldPush is RunAgain from fromStep, the step whose push was held,
// letting the run push it.
func (s *Store) AllowHeldPush(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, fromStep string) (Job, error) {
	return s.RunAgain(ctx, jobID, by, actsFor, Again{FromStep: fromStep, AllowHeldPush: true})
}

// Reply adds a person's comments to a job's log for its next run, whose prompt
// is the whole log. A job with no active run runs again on the same branch at
// once. One whose run is queued, running or paused at a gate keeps them for
// its next run. A run that ends meanwhile runs the job again instead of
// ending it. It returns jobs.ErrStillWorking for a job that ended while a run
// of it, or of another job of its automation, is still active. It returns
// jobs.ErrIssueTaken, naming the job, when another job holds its issue.
func (s *Store) Reply(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, comments []jobs.Comment) (Job, error) {
	job, err := s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
		if err := checkIssueFree(ctx, tx, job); err != nil {
			return nil, err
		}
		busy, err := s.busy(ctx, tx, job)
		return jobs.Reply{By: by, ActsFor: actsFor, Comments: comments, Busy: busy}, err
	})
	if err != nil && isScheduleActiveUniqueViolation(err) {
		return Job{}, jobs.ErrStillWorking
	}
	if err != nil && isIssueActiveUniqueViolation(err) {
		return Job{}, s.issueTaken(ctx, jobID)
	}
	return job, err
}

func (s *Store) runAgain(ctx context.Context, jobID string, event jobs.RunAgain) (Job, error) {
	job, err := s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
		if err := checkIssueFree(ctx, tx, job); err != nil {
			return nil, err
		}
		var err error
		if event.Busy, err = s.busy(ctx, tx, job); err != nil {
			return nil, err
		}
		if event.FromStep != "" {
			event.CheckpointRun, err = s.resumableRun(ctx, tx, jobID)
		}
		return event, err
	})
	if err != nil && isScheduleActiveUniqueViolation(err) {
		return Job{}, jobs.ErrStillWorking
	}
	if err != nil && isIssueActiveUniqueViolation(err) {
		return Job{}, s.issueTaken(ctx, jobID)
	}
	return job, err
}

// resumableRun is the job's latest run when it saved a checkpoint a new
// run can resume from, or empty.
func (s *Store) resumableRun(ctx context.Context, tx transaction, jobID string) (string, error) {
	latest, _, err := s.runs.LatestCheckpointTx(ctx, tx.Tx, jobID)
	return latest.RunID, err
}
