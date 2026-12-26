package jobstore

import (
	"context"
	"time"

	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/tsune/internal/runs"
)

// A job's active runs only grow while the caller holds the job's row, so the
// count stays true until the transaction ends.
func countActiveRuns(ctx context.Context, tx transaction, jobID string) (int, error) {
	active, err := tx.CountActiveRuns(ctx, sqlitedb.CountActiveRunsParams{JobID: jobID, Queued: string(runs.Queued), Running: string(runs.Running)})
	return int(active), err
}

// The caller of mayQueueRun holds the job's row.
func mayQueueRun(ctx context.Context, tx transaction, job record.Job, now time.Time) error {
	active, err := countActiveRuns(ctx, tx, job.ID)
	if err != nil {
		return err
	}
	return job.MayQueueRun(active, now)
}

func (s *Store) RunningJobIDs(ctx context.Context) (map[string]bool, error) {
	return runningJobIDs(ctx, s.pool)
}

func runningJobIDs(ctx context.Context, q queries) (map[string]bool, error) {
	ids, err := q.ListRunningJobs(ctx, string(runs.Running))
	return set(ids), err
}

func set(ids []string) map[string]bool {
	found := make(map[string]bool, len(ids))
	for _, id := range ids {
		found[id] = true
	}
	return found
}

// The caller of deleteRuns holds the job's row and checked that no run of it
// is active.
func deleteRuns(ctx context.Context, tx transaction, jobID string) error {
	for _, remove := range []func(context.Context, string) error{
		tx.DeleteJobRunEvents,
		tx.DeleteJobProgress,
		tx.DeleteJobStages,
		tx.DeleteJobPatches,
		tx.DeleteJobCheckpoints,
		tx.DeleteJobRuns,
	} {
		if err := remove(ctx, jobID); err != nil {
			return err
		}
	}
	return nil
}
