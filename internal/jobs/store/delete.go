package jobstore

import (
	"context"

	"github.com/LeonBerner/tsune/internal/ship"
)

func (s *Store) DeleteJob(ctx context.Context, jobID string) error {
	return s.inTx(ctx, func(tx transaction) error {
		job, err := loadJobForUpdate(ctx, tx, jobID)
		if err != nil {
			return err
		}
		active, err := countActiveRuns(ctx, tx, jobID)
		if err != nil {
			return err
		}
		if err = job.MayDelete(active, ship.StoredWatchWaits(job.Shipping)); err != nil {
			return err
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
