package jobstore

import (
	"context"
	"slices"
	"strings"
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

// protectedJob is the condition for a job whose runs keep all their blobs: a
// job that is working, waiting or in review, or that waits at a gate. Its
// arguments are the three states.
const protectedJob = `(state IN (?,?,?) OR gate_waiting_since IS NOT NULL OR COALESCE(gate_step,'') <> '')`

// protectedJobs lists the jobs whose runs keep all their blobs.
func protectedJobs(ctx context.Context, q querier) ([]string, error) {
	return idsOf(ctx, q, `SELECT id FROM tickets WHERE `+protectedJob, jobs.Working, jobs.Waiting, jobs.PRReady)
}

// freeCheckpoints says which of the expired checkpoints may go. It locks the
// jobs that own them, in the order of their IDs so that two prunes never wait
// on each other, and reads each one's protection and resume_checkpoint_run
// under that lock. Locking a job before touching its runs is the rule
// RerunFromStep and ApproveGate follow too, so a job that has just chosen a
// checkpoint to resume from is seen here, or waits for this transaction.
func (s *Store) freeCheckpoints(ctx context.Context, q querier, expired []runstore.ExpiredCheckpoint) ([]string, error) {
	if len(expired) == 0 {
		return nil, nil
	}
	owners := make([]string, 0, len(expired))
	for _, checkpoint := range expired {
		owners = append(owners, checkpoint.JobID)
	}
	slices.Sort(owners)
	owners = slices.Compact(owners)
	arguments := []any{jobs.Working, jobs.Waiting, jobs.PRReady}
	for _, owner := range owners {
		arguments = append(arguments, owner)
	}
	rows, err := q.QueryContext(ctx, `SELECT id, `+protectedJob+`, COALESCE(resume_checkpoint_run,'') FROM tickets WHERE id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(owners)), ",")+`) ORDER BY id`+s.forUpdate(), arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type hold struct {
		protected bool
		resume    string
	}
	holds := make(map[string]hold, len(owners))
	for rows.Next() {
		var id string
		var h hold
		if err := rows.Scan(&id, &h.protected, &h.resume); err != nil {
			return nil, err
		}
		holds[id] = h
	}
	if err := rows.Err(); err != nil {
		return nil, err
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
// gate checkpoint. It names the tickets that keep their blobs, and the runs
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
		free, err := s.freeCheckpoints(ctx, tx, expired)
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
