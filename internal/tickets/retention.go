package tickets

import (
	"context"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

const (
	// DefaultBlobRetention is how long finished run_activity_events, run_patches,
	// and run_progress rows are kept for inactive tickets before pruning.
	DefaultBlobRetention = 30 * 24 * time.Hour
	// DefaultCheckpointRetention is how long run_checkpoints rows are kept for
	// finished runs of terminal/non-waiting tickets before pruning.
	DefaultCheckpointRetention = 7 * 24 * time.Hour
)

// RetentionPolicy configures retention TTLs for PruneRunBlobs. Zero or negative
// durations fall back to DefaultBlobRetention and DefaultCheckpointRetention.
type RetentionPolicy struct {
	BlobTTL       time.Duration
	CheckpointTTL time.Duration
}

// protectedJobs lists the jobs whose runs keep all their blobs: the jobs that
// are working, waiting or in review, and any that waits at a gate.
func protectedJobs(ctx context.Context, q querier) ([]string, error) {
	return idsOf(ctx, q, `SELECT id FROM tickets WHERE state IN (?,?,?) OR gate_waiting_since IS NOT NULL OR gate_step <> ''`, jobs.Working, jobs.Waiting, jobs.PRReady)
}

// resumeCheckpoints lists the runs whose checkpoint a job will resume from.
func resumeCheckpoints(ctx context.Context, q querier) ([]string, error) {
	return idsOf(ctx, q, `SELECT resume_checkpoint_run FROM tickets WHERE resume_checkpoint_run <> ''`)
}

func idsOf(ctx context.Context, q querier, query string, arguments ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// PruneRunBlobs deletes aged payload blobs (run_activity_events, run_patches,
// run_progress, and run_checkpoints) belonging to finished runs of inactive
// tickets while preserving tickets, runs, run_stages, and all rows belonging
// to active (working, waiting, pr_ready) tickets or tickets with an active
// gate checkpoint. It names the tickets and the checkpoints to keep, and the
// runs store prunes the rest, in one transaction.
func (s *Store) PruneRunBlobs(ctx context.Context, policy RetentionPolicy) (runstore.PruneResult, error) {
	if policy.BlobTTL <= 0 {
		policy.BlobTTL = DefaultBlobRetention
	}
	if policy.CheckpointTTL <= 0 {
		policy.CheckpointTTL = DefaultCheckpointRetention
	}
	now := s.now().UTC()

	var result runstore.PruneResult
	err := s.inTx(ctx, func(tx querier) error {
		protected, err := protectedJobs(ctx, tx)
		if err != nil {
			return err
		}
		keep, err := resumeCheckpoints(ctx, tx)
		if err != nil {
			return err
		}
		result, err = s.runs.PruneBlobs(ctx, tx, runstore.Pruning{
			BlobsBefore:       now.Add(-policy.BlobTTL),
			CheckpointsBefore: now.Add(-policy.CheckpointTTL),
			ProtectedJobs:     protected,
			KeepCheckpoints:   keep,
		})
		return err
	})
	if err != nil {
		return runstore.PruneResult{}, err
	}
	return result, nil
}
