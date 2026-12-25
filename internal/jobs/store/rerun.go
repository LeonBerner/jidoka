package jobstore

import (
	"context"
	"fmt"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

// For RunAgain, a cancelled run that did not stop yet still counts as running.
func (s *Store) RunAgain(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, again record.Again) (record.Job, error) {
	again.FromStep = strings.TrimSpace(again.FromStep)
	if again.FromStep == "" && again.AllowHeldPush {
		return record.Job{}, record.ErrInvalidResumeStep
	}
	if again.Budget != nil {
		if err := again.Budget.Validate(); err != nil {
			return record.Job{}, fmt.Errorf("%w: %w", record.ErrInvalidBudget, err)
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

func (s *Store) Rerun(ctx context.Context, jobID, by string, actsFor jobs.ActsFor) (record.Job, error) {
	return s.RunAgain(ctx, jobID, by, actsFor, record.Again{})
}

// RerunFromStep is RunAgain from fromStep, which must not be empty.
func (s *Store) RerunFromStep(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, fromStep string) (record.Job, error) {
	if strings.TrimSpace(fromStep) == "" {
		return record.Job{}, record.ErrInvalidResumeStep
	}
	return s.RunAgain(ctx, jobID, by, actsFor, record.Again{FromStep: fromStep})
}

func (s *Store) AllowHeldPush(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, fromStep string) (record.Job, error) {
	return s.RunAgain(ctx, jobID, by, actsFor, record.Again{FromStep: fromStep, AllowHeldPush: true})
}

func (s *Store) Reply(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, comments []jobs.Comment) (record.Job, error) {
	job, err := s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job record.Job) (jobs.Event, error) {
		if err := checkIssueFree(ctx, tx, job); err != nil {
			return nil, err
		}
		busy, err := s.busy(ctx, tx, job)
		return jobs.Reply{By: by, ActsFor: actsFor, Comments: comments, Busy: busy}, err
	})
	if err != nil && isScheduleActiveUniqueViolation(err) {
		return record.Job{}, jobs.ErrStillWorking
	}
	if err != nil && isIssueActiveUniqueViolation(err) {
		return record.Job{}, s.issueTaken(ctx, jobID)
	}
	return job, err
}

func (s *Store) runAgain(ctx context.Context, jobID string, event jobs.RunAgain) (record.Job, error) {
	job, err := s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job record.Job) (jobs.Event, error) {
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
		return record.Job{}, jobs.ErrStillWorking
	}
	if err != nil && isIssueActiveUniqueViolation(err) {
		return record.Job{}, s.issueTaken(ctx, jobID)
	}
	return job, err
}

// The caller of judgedRun holds the job's row, which every dropCheckpoints
// holds too, so the checkpoint still exists when the transaction commits.
func judgedRun(ctx context.Context, tx transaction, job record.Job, judged string, inState bool) (string, error) {
	latest, _, err := latestCheckpoint(ctx, tx, job.ID)
	if err == nil && inState && judged != "" && judged != latest.RunID {
		err = jobs.ErrStale
	}
	return latest.RunID, err
}
