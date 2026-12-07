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

// Retention is how long a job keeps each kind of data it leaves behind in full.
// ApplyRetention walks it, one kind at a time:
//
//	data                                    kept for     then
//	a run's process output                  Output       compacted to the end of each step
//	a run's other activity, patch, progress Blobs        deleted
//	a job event's snapshot                  Blobs        emptied, except the newest of its job
//	a run's checkpoint                      Checkpoints  deleted, unless its job resumes from it
//
// A run's data ages from when the run ended, and a snapshot from when its event
// was written. A job that is working, waiting or in review, or that waits at a
// gate, keeps all of it, and so does a job with a queued or running run. Jobs,
// runs, steps and the facts of every event are kept for the job's life. A zero
// duration takes the default.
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

// Expired is what ApplyRetention did to each kind of data.
type Expired struct {
	// CompactedRuns is how many runs had their output compacted.
	CompactedRuns  int64
	ActivityEvents int64
	Patches        int64
	Progress       int64
	Checkpoints    int64
	// Snapshots is how many job events had their snapshot emptied.
	Snapshots int64
}

// Total is how many runs and rows ApplyRetention changed.
func (e Expired) Total() int64 {
	return e.CompactedRuns + e.ActivityEvents + e.Patches + e.Progress + e.Checkpoints + e.Snapshots
}

// runsPerCompaction is how many runs one transaction compacts. A run holds up
// to 32 MiB of output, so a backlog never holds the database for longer than
// one run takes.
const runsPerCompaction = 1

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

// ApplyRetention ages out what the jobs and their runs left behind, as keep
// says. It names the jobs that keep everything, and the runs store prunes their
// runs' blobs, in one transaction that also empties the old snapshots and frees
// the expired checkpoints. A checkpoint is the one blob a job resumes from, so
// its job is locked first. Then it compacts the output of the old runs, each in
// a transaction of its own. Every step converges, so a pass that stops halfway
// is finished by the next.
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
