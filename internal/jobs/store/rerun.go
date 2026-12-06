package jobstore

import (
	"context"
	"fmt"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
)

// Rerun starts a job's pipeline again from the first step, on the same branch.
// It works on any job with nothing running: done, failed, cancelled, or with
// its pull request open. A cancelled run that has not stopped yet still counts
// as running. The request is logged as a comment from by, so the
// next run sees it and the lost-runner count starts again.
func (s *Store) Rerun(ctx context.Context, jobID, by string) (Job, error) {
	return s.runAgain(ctx, jobID, jobs.RunAgain{By: by, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: "Run the job again."}}})
}

// RerunFromStep resumes a failed job from fromStep using the checkpoint saved
// by its latest failed run. It returns jobs.ErrNoCheckpoint when the latest run
// has no saved checkpoint, or jobs.ErrStillWorking when a run is still active.
func (s *Store) RerunFromStep(ctx context.Context, jobID, by, fromStep string) (Job, error) {
	fromStep = strings.TrimSpace(fromStep)
	if fromStep == "" {
		return Job{}, ErrInvalidResumeStep
	}
	return s.runAgain(ctx, jobID, jobs.RunAgain{By: by, Touch: jobs.TouchRerun, Comments: []jobs.Comment{{Body: fmt.Sprintf("Retry from step %s.", fromStep)}}, FromStep: fromStep})
}

// Reply adds comments to an ended job and runs it again on the same
// branch. The new run's prompt is the whole log, so it sees them. It returns
// jobs.ErrStillWorking while any run of the job is queued or running.
func (s *Store) Reply(ctx context.Context, jobID, by string, comments []jobs.Comment) (Job, error) {
	return s.runAgain(ctx, jobID, jobs.RunAgain{By: by, Touch: jobs.TouchReply, Comments: comments})
}

func (s *Store) runAgain(ctx context.Context, jobID string, event jobs.RunAgain) (Job, error) {
	job, err := s.applyLocked(ctx, jobID, s.now(), func(tx transaction, job Job) (jobs.Event, error) {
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
	return job, err
}

// resumableRun is the job's latest run when it saved a checkpoint a new
// run can resume from, or empty.
func (s *Store) resumableRun(ctx context.Context, tx transaction, jobID string) (string, error) {
	latest, _, err := s.runs.LatestCheckpointTx(ctx, tx.Tx, jobID)
	return latest.RunID, err
}

// retell makes the job's tracker hear these milestones again.
func retell(ctx context.Context, q queries, jobID string, milestones []jobs.Milestone) error {
	kinds := make([]string, len(milestones))
	for i, milestone := range milestones {
		kinds[i] = string(milestone)
	}
	return q.DeleteReports(ctx, sqlitedb.DeleteReportsParams{JobID: jobID, Kinds: names(kinds)})
}
