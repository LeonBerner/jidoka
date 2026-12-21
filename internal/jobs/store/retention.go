package jobstore

import (
	"context"
	"slices"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// A job that works, waits or is in review, or has a queued or running run,
// keeps all of its data. A zero duration takes the default.
type Retention struct {
	Output      time.Duration
	Blobs       time.Duration
	Checkpoints time.Duration
}

// The retention a zero field of Retention takes, the same as the config's.
const (
	DefaultOutputRetention     = 7 * 24 * time.Hour
	DefaultBlobRetention       = 30 * 24 * time.Hour
	DefaultCheckpointRetention = 7 * 24 * time.Hour
)

func (r Retention) withDefaults() Retention {
	if r.Output <= 0 {
		r.Output = DefaultOutputRetention
	}
	if r.Blobs <= 0 {
		r.Blobs = DefaultBlobRetention
	}
	if r.Checkpoints <= 0 {
		r.Checkpoints = DefaultCheckpointRetention
	}
	return r
}

type Expired struct {
	CompactedRuns  int64
	ActivityEvents int64
	Patches        int64
	Progress       int64
	Checkpoints    int64
	Snapshots      int64
}

func (e Expired) Total() int64 {
	return e.CompactedRuns + e.ActivityEvents + e.Patches + e.Progress + e.Checkpoints + e.Snapshots
}

// runsPerCompaction is how many runs one transaction compacts. A run holds up
// to 32 MiB of output, so a backlog never holds the database for longer than
// one run takes.
const runsPerCompaction = 1

func protectedJobs(ctx context.Context, q queries) ([]string, error) {
	return q.ListProtectedJobs(ctx, sqlitedb.ListProtectedJobsParams{
		Working: string(jobs.Working), Waiting: string(jobs.Waiting), PrReady: string(jobs.PRReady),
	})
}

// freeCheckpoints locks the jobs in the order of their IDs, so two prunes never
// wait on each other. RerunFromStep and ApproveGate also lock a job before they
// touch its runs. So this function sees a job that just chose a checkpoint.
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

// Every step of ApplyRetention converges, so a pass that stops halfway is
// finished by the next.
func (s *Store) ApplyRetention(ctx context.Context, keep Retention) (Expired, error) {
	keep = keep.withDefaults()
	var expired Expired
	err := s.inTx(ctx, func(tx transaction) error {
		protected, err := protectedJobs(ctx, tx)
		if err != nil {
			return err
		}
		pruned, err := s.runs.PruneBlobs(ctx, tx.Tx, runstore.Aged{Age: keep.Blobs, ProtectedJobs: protected})
		if err != nil {
			return err
		}
		expired.ActivityEvents, expired.Patches, expired.Progress = pruned.ActivityEvents, pruned.Patches, pruned.Progress
		if expired.Snapshots, err = tx.ClearSnapshots(ctx, sqlitedb.ClearSnapshotsParams{
			Before: database.Stamp(s.now().Add(-keep.Blobs)), ProtectedJobs: names(protected),
		}); err != nil {
			return err
		}
		checkpoints, err := s.runs.ExpiredCheckpoints(ctx, tx.Tx, keep.Checkpoints)
		if err != nil {
			return err
		}
		free, err := freeCheckpoints(ctx, tx, checkpoints)
		if err != nil {
			return err
		}
		expired.Checkpoints, err = s.runs.DeleteCheckpoints(ctx, tx.Tx, free)
		return err
	})
	if err != nil {
		return Expired{}, err
	}
	for {
		var took int
		var changed int64
		err := s.inTx(ctx, func(tx transaction) error {
			protected, err := protectedJobs(ctx, tx)
			if err != nil {
				return err
			}
			took, changed, err = s.runs.CompactOutput(ctx, tx.Tx, runstore.Aged{Age: keep.Output, ProtectedJobs: protected}, runsPerCompaction)
			return err
		})
		if err != nil {
			return expired, err
		}
		expired.CompactedRuns += changed
		if took < runsPerCompaction {
			return expired, nil
		}
	}
}
