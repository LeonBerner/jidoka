package jobstore

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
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
}

func (e Expired) Total() int64 {
	return e.CompactedRuns + e.ActivityEvents + e.Patches + e.Progress + e.Checkpoints
}

// retentionPage is the most jobs that one transaction locks, so a backlog never
// holds every old job at once.
const retentionPage = 100

func protectedJobs(ctx context.Context, q queries) ([]string, error) {
	return q.ListProtectedJobs(ctx, sqlitedb.ListProtectedJobsParams{
		Working: string(jobs.Working), Waiting: string(jobs.Waiting), PrReady: string(jobs.PRReady),
	})
}

// lockUnprotected returns the run that each job will resume from, and leaves out
// a job that is gone or that keeps its data. It locks the jobs in the order of
// their IDs, so two prunes never wait on each other.
func lockUnprotected(ctx context.Context, tx transaction, jobIDs []string) (map[string]string, error) {
	if len(jobIDs) == 0 {
		return nil, nil
	}
	locked, err := tx.LockJobsForPrune(ctx, sqlitedb.LockJobsForPruneParams{
		Working: string(jobs.Working), Waiting: string(jobs.Waiting), PrReady: string(jobs.PRReady), Ids: names(jobIDs),
	})
	if err != nil {
		return nil, err
	}
	resumes := make(map[string]string, len(locked))
	for _, row := range locked {
		if row.Protected == 0 {
			resumes[row.ID] = row.ResumeCheckpointRun
		}
	}
	return resumes, nil
}

// RerunFromStep and ApproveGate also lock a job before they touch its runs. So
// freeCheckpoints sees a job that just chose a checkpoint.
func freeCheckpoints(ctx context.Context, tx transaction, expired []jobRun) ([]string, error) {
	owners := make([]string, 0, len(expired))
	for _, checkpoint := range expired {
		owners = append(owners, checkpoint.JobID)
	}
	slices.Sort(owners)
	resumes, err := lockUnprotected(ctx, tx, slices.Compact(owners))
	if err != nil {
		return nil, err
	}
	var free []string
	for _, checkpoint := range expired {
		if resume, ok := resumes[checkpoint.JobID]; ok && resume != checkpoint.RunID {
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
	for _, step := range []func(context.Context, Retention, *Expired) error{s.pruneOldBlobs, s.dropOldCheckpoints, s.compactOldOutput} {
		if err := step(ctx, keep, &expired); err != nil {
			return expired, err
		}
	}
	return expired, nil
}

func (s *Store) pruneOldBlobs(ctx context.Context, keep Retention, expired *Expired) error {
	before := s.now().Add(-keep.Blobs)
	for after := ""; ; {
		var page []string
		var pruned prunedBlobs
		err := s.inTx(ctx, func(tx transaction) error {
			protected, err := protectedJobs(ctx, tx)
			if err != nil {
				return err
			}
			if page, err = jobsToPrune(ctx, tx, before, protected, after, retentionPage); err != nil {
				return err
			}
			free, err := lockUnprotected(ctx, tx, page)
			if err != nil {
				return err
			}
			pruned, err = pruneBlobs(ctx, tx, before, slices.Collect(maps.Keys(free)))
			return err
		})
		if err != nil {
			return err
		}
		expired.ActivityEvents += pruned.ActivityEvents
		expired.Patches += pruned.Patches
		expired.Progress += pruned.Progress
		if len(page) < retentionPage {
			return nil
		}
		after = page[len(page)-1]
	}
}

func (s *Store) dropOldCheckpoints(ctx context.Context, keep Retention, expired *Expired) error {
	before := s.now().Add(-keep.Checkpoints)
	for after := ""; ; {
		var page []jobRun
		var dropped int64
		err := s.inTx(ctx, func(tx transaction) error {
			protected, err := protectedJobs(ctx, tx)
			if err != nil {
				return err
			}
			if page, err = expiredCheckpoints(ctx, tx, before, protected, after, retentionPage); err != nil {
				return err
			}
			free, err := freeCheckpoints(ctx, tx, page)
			if err != nil {
				return err
			}
			dropped, err = deleteCheckpoints(ctx, tx, free)
			return err
		})
		if err != nil {
			return err
		}
		expired.Checkpoints += dropped
		if len(page) < retentionPage {
			return nil
		}
		after = page[len(page)-1].RunID
	}
}

// One transaction compacts one run, because a run holds up to 32 MiB of output.
func (s *Store) compactOldOutput(ctx context.Context, keep Retention, expired *Expired) error {
	before := s.now().Add(-keep.Output)
	var last endedRun
	for {
		var next endedRun
		found, compacted := false, false
		err := s.inTx(ctx, func(tx transaction) error {
			protected, err := protectedJobs(ctx, tx)
			if err != nil {
				return err
			}
			if next, found, err = nextRunToCompact(ctx, tx, before, protected, last); err != nil || !found {
				return err
			}
			free, err := lockUnprotected(ctx, tx, []string{next.JobID})
			if err != nil {
				return err
			}
			if _, ok := free[next.JobID]; ok {
				compacted, err = compactOutput(ctx, tx, next.RunID, keep.Output)
			}
			return err
		})
		if err != nil || !found {
			return err
		}
		if compacted {
			expired.CompactedRuns++
		}
		last = next
	}
}
