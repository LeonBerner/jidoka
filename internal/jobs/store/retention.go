package jobstore

import (
	"context"
	"slices"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

const (
	// DefaultBlobRetention is how long finished run_activity_events, run_patches,
	// and run_progress rows are kept for inactive jobs before pruning.
	DefaultBlobRetention = 30 * 24 * time.Hour
	// DefaultCheckpointRetention is how long run_checkpoints rows are kept for
	// finished runs of terminal/non-waiting jobs before pruning.
	DefaultCheckpointRetention = 7 * 24 * time.Hour
)

// RetentionPolicy configures retention TTLs for PruneRunBlobs. Zero or negative
// durations fall back to DefaultBlobRetention and DefaultCheckpointRetention.
type RetentionPolicy struct {
	BlobTTL       time.Duration
	CheckpointTTL time.Duration
}

// protectedJobs lists the jobs whose runs keep all their blobs: the jobs that
// are working, waiting or in review, or that wait at a gate.
func protectedJobs(ctx context.Context, q queries) ([]string, error) {
	return q.ListProtectedJobs(ctx, sqlitedb.ListProtectedJobsParams{
		Working: string(jobs.Working), Waiting: string(jobs.Waiting), PrReady: string(jobs.PRReady),
	})
}

// freeCheckpoints says which of the expired checkpoints may go. It locks the
// jobs that own them, in the order of their IDs so that two prunes never wait
// on each other, and reads each one's protection and resume_checkpoint_run
// under that lock. Locking a job before touching its runs is the rule
// RerunFromStep and ApproveGate follow too, so a job that has just chosen a
// checkpoint to resume from is seen here, or waits for this transaction.
func freeCheckpoints(ctx context.Context, q queries, expired []runstore.ExpiredCheckpoint) ([]string, error) {
	if len(expired) == 0 {
		return nil, nil
	}
	owners := make([]string, 0, len(expired))
	for _, checkpoint := range expired {
		owners = append(owners, checkpoint.JobID)
	}
	slices.Sort(owners)
	owners = slices.Compact(owners)
	locked, err := q.LockJobsForPrune(ctx, sqlitedb.LockJobsForPruneParams{
		Working: string(jobs.Working), Waiting: string(jobs.Waiting), PrReady: string(jobs.PRReady), Ids: names(owners),
	})
	if err != nil {
		return nil, err
	}
	type hold struct {
		protected bool
		resume    string
	}
	holds := make(map[string]hold, len(owners))
	for _, row := range locked {
		holds[row.ID] = hold{protected: row.Protected != 0, resume: row.ResumeCheckpointRun}
	}
	var free []string
	for _, checkpoint := range expired {
		// A job that is gone is not in holds. Deleting a job deletes its checkpoints.
		if h, ok := holds[checkpoint.JobID]; ok && !h.protected && h.resume != checkpoint.RunID {
			free = append(free, checkpoint.RunID)
		}
	}
	return free, nil
}

// PruneRunBlobs deletes aged payload blobs (run_activity_events, run_patches,
// run_progress, and run_checkpoints) belonging to finished runs of inactive
// jobs while preserving jobs, runs, run_stages, and all rows belonging
// to active (working, waiting, pr_ready) jobs or jobs with an active
// gate checkpoint. It names the jobs that keep their blobs, and the runs
// store prunes the rest, in one transaction. A checkpoint is the one blob a
// job resumes from, so its job is locked first.
func (s *Store) PruneRunBlobs(ctx context.Context, policy RetentionPolicy) (runstore.PruneResult, error) {
	if policy.BlobTTL <= 0 {
		policy.BlobTTL = DefaultBlobRetention
	}
	if policy.CheckpointTTL <= 0 {
		policy.CheckpointTTL = DefaultCheckpointRetention
	}
	now := s.now().UTC()

	var result runstore.PruneResult
	err := s.inTx(ctx, func(tx transaction) error {
		protected, err := protectedJobs(ctx, tx)
		if err != nil {
			return err
		}
		if result, err = s.runs.PruneBlobs(ctx, tx.Tx, runstore.Pruning{
			BlobsBefore:   now.Add(-policy.BlobTTL),
			ProtectedJobs: protected,
		}); err != nil {
			return err
		}
		expired, err := s.runs.ExpiredCheckpoints(ctx, tx.Tx, now.Add(-policy.CheckpointTTL))
		if err != nil {
			return err
		}
		free, err := freeCheckpoints(ctx, tx, expired)
		if err != nil {
			return err
		}
		result.Checkpoints, err = s.runs.DeleteCheckpoints(ctx, tx.Tx, free)
		return err
	})
	if err != nil {
		return runstore.PruneResult{}, err
	}
	return result, nil
}
