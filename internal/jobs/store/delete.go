package jobstore

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// DeleteJob permanently removes a job and every row belonging to it or
// its runs. It returns ErrNotFound when the job does not exist and
// jobs.ErrStillWorking when the job is still working or has a queued or running
// run.
func (s *Store) DeleteJob(ctx context.Context, jobID string) error {
	return s.inTx(ctx, func(tx transaction) error {
		job, err := loadJobForUpdate(ctx, tx, jobID)
		if err != nil {
			return err
		}
		if job.State == jobs.Working || job.State == jobs.Waiting {
			return jobs.ErrStillWorking
		}
		active, err := s.runs.ActiveCount(ctx, tx.Tx, jobID)
		if err != nil {
			return err
		}
		if active > 0 {
			return jobs.ErrStillWorking
		}
		if err = s.runs.DeleteForJob(ctx, tx.Tx, jobID); err != nil {
			return err
		}
		for _, remove := range []func(context.Context, string) error{
			tx.DeleteJobEntries,
			tx.DeleteJobEvents,
			tx.DeleteJobReports,
			tx.DeleteTouches,
			tx.DeleteParentPendingTriggers,
			tx.DeleteJobOutbox,
			tx.DeleteJob,
		} {
			if err = remove(ctx, jobID); err != nil {
				return err
			}
		}
		tx.changed(jobID, "")
		return nil
	})
}
