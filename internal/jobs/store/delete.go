package jobstore

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

func (s *Store) DeleteJob(ctx context.Context, jobID string) error {
	return s.inTx(ctx, func(tx transaction) error {
		job, err := loadJobForUpdate(ctx, tx, jobID)
		if err != nil {
			return err
		}
		if job.State == jobs.Working || job.State == jobs.Waiting {
			return jobs.ErrStillWorking
		}
		active, err := countActiveRuns(ctx, tx, jobID)
		if err != nil {
			return err
		}
		if active > 0 {
			return jobs.ErrStillWorking
		}
		if err = deleteLockedJob(ctx, tx, jobID); err != nil {
			return err
		}
		tx.changed(jobID, "")
		return nil
	})
}

func deleteLockedJob(ctx context.Context, tx transaction, jobID string) error {
	if err := deleteRuns(ctx, tx, jobID); err != nil {
		return err
	}
	for _, remove := range []func(context.Context, string) error{
		tx.DeleteJobEntries,
		tx.DeleteJobEvents,
		tx.DeleteTouches,
		tx.DeleteJobOutbox,
		tx.DeleteJob,
	} {
		if err := remove(ctx, jobID); err != nil {
			return err
		}
	}
	return nil
}
