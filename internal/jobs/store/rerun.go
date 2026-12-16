package jobstore

import (
	"context"
	"fmt"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// Rerun starts a job's pipeline again from the first step, on the same branch.
// It works on any job with nothing running: done, failed, cancelled, or with
// its pull request open. A cancelled run that has not stopped yet still counts
// as running. The request is logged as a comment from by, so the
// next run sees it and the lost-runner count starts again. The job acts for
// actsFor, who by is, from then on; empty leaves who it acts for as it is.
func (s *Store) Rerun(ctx context.Context, jobID, by string, actsFor jobs.ActsFor) (Job, error) {
	return s.runAgain(ctx, jobID, jobs.RunAgain{By: by, ActsFor: actsFor, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: "Run the job again."}}})
}

// RerunFromStep resumes a failed job from fromStep using the checkpoint saved
// by its latest failed run. It returns jobs.ErrNoCheckpoint when the latest run
// has no saved checkpoint, or jobs.ErrStillWorking when a run is still active.
func (s *Store) RerunFromStep(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, fromStep string) (Job, error) {
	fromStep = strings.TrimSpace(fromStep)
	if fromStep == "" {
		return Job{}, ErrInvalidResumeStep
	}
	return s.runAgain(ctx, jobID, jobs.RunAgain{By: by, ActsFor: actsFor, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: fmt.Sprintf("Retry from step %s.", fromStep)}}, FromStep: fromStep})
}

// AllowHeldPush is RerunFromStep for a job whose push was held at fromStep. The
// run pushes what the push guard holds there, and the job records that by let
// it. It returns jobs.ErrNoHeldPush when no push was held at that step.
func (s *Store) AllowHeldPush(ctx context.Context, jobID, by string, actsFor jobs.ActsFor, fromStep string) (Job, error) {
	return s.runAgain(ctx, jobID, jobs.RunAgain{By: by, ActsFor: actsFor, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: fmt.Sprintf("Retry from step %s and allow the held push.", fromStep)}}, FromStep: fromStep, AllowHeldPush: true})
}

// Reply adds a person's comments to a job's log for its next run, whose prompt
// is the whole log. A job with no run going runs again on the same branch at
// once. One whose run is queued, running or paused at a gate keeps them for
// its next run, and a run that ends meanwhile runs the job again instead of
// ending it. It returns jobs.ErrStillWorking for a job that ended while a run
// of it, or of another job of its automation, is still going, and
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
