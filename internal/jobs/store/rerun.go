package jobstore

import (
	"context"
	"fmt"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

type Again struct {
	FromStep      string
	AllowHeldPush bool
	Budget        *runnerv1.Budget
	// CheckpointRun, when set, is the run whose checkpoint FromStep was judged by.
	CheckpointRun string
}

// For RunAgain, a cancelled run that did not stop yet still counts as running.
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
		FromStep: again.FromStep, AllowHeldPush: again.AllowHeldPush, Budget: again.Budget, CheckpointRun: again.CheckpointRun,
	})
}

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

func (s *Store) AllowHeldPush(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, fromStep string) (Job, error) {
	return s.RunAgain(ctx, jobID, by, actsFor, Again{FromStep: fromStep, AllowHeldPush: true})
}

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
			ended := job.State != jobs.Working && job.State != jobs.Waiting
			event.CheckpointRun, err = judgedRun(ctx, tx, job, event.CheckpointRun, ended)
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

// The caller of judgedRun holds the job's row, which every dropCheckpoints
// holds too, so the checkpoint still exists when the transaction commits.
func judgedRun(ctx context.Context, tx transaction, job Job, judged string, inState bool) (string, error) {
	latest, _, err := latestCheckpoint(ctx, tx, job.ID)
	if err == nil && inState && judged != "" && judged != latest.RunID {
		err = jobs.ErrStale
	}
	return latest.RunID, err
}
