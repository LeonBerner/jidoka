package runstore

import (
	"context"
	"database/sql"
	"time"

	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

// Pruning says which payload blobs of finished runs have aged out.
type Pruning struct {
	// BlobsBefore: a finished run that ended before it loses its activity
	// events, patch and progress.
	BlobsBefore time.Time
	// ProtectedJobs keep all their runs' blobs, such as the jobs still working
	// or waiting at a gate. A run of a job that has a queued or running run keeps
	// them too.
	ProtectedJobs []string
}

// PruneResult reports how many rows were deleted from each table. PruneBlobs
// counts the first three. DeleteCheckpoints returns the fourth.
type PruneResult struct {
	ActivityEvents int64
	Patches        int64
	Progress       int64
	Checkpoints    int64
}

// Total returns the total number of pruned rows across all blob tables.
func (r PruneResult) Total() int64 {
	return r.ActivityEvents + r.Patches + r.Progress + r.Checkpoints
}

// PruneBlobs deletes the aged activity events, patches and progress of
// finished runs, inside the caller's transaction tx, keeping the runs and their
// stages. The caller names the jobs that keep theirs. No run resumes from these
// blobs, so the caller need not hold the jobs' rows.
func (s *Store) PruneBlobs(ctx context.Context, tx *sql.Tx, p Pruning) (PruneResult, error) {
	protected, err := names(p.ProtectedJobs)
	if err != nil {
		return PruneResult{}, err
	}
	queries := s.bind(tx)
	queued, running := string(runs.Queued), string(runs.Running)
	before := stamp(p.BlobsBefore)

	var result PruneResult
	if result.ActivityEvents, err = queries.PruneEvents(ctx, sqlitedb.PruneEventsParams{Queued: queued, Running: running, Before: before, ProtectedJobs: protected}); err != nil {
		return result, err
	}
	if result.Patches, err = queries.PrunePatches(ctx, sqlitedb.PrunePatchesParams{Queued: queued, Running: running, Before: before, ProtectedJobs: protected}); err != nil {
		return result, err
	}
	result.Progress, err = queries.PruneProgress(ctx, sqlitedb.PruneProgressParams{Queued: queued, Running: running, Before: before, ProtectedJobs: protected})
	return result, err
}

// ExpiredCheckpoint is a saved checkpoint old enough to prune, and the job
// whose run saved it.
type ExpiredCheckpoint struct {
	RunID string
	JobID string
}

// ExpiredCheckpoints lists the checkpoints of runs that ended before cutoff,
// whose job has no queued or running run, inside the caller's transaction tx.
// It is only where to look. Whether a job will still resume from one is for the
// job's owner to say once it holds the job's row, because the list is stale as
// soon as it is read. Pass the runs that are still free to DeleteCheckpoints.
func (s *Store) ExpiredCheckpoints(ctx context.Context, tx *sql.Tx, cutoff time.Time) ([]ExpiredCheckpoint, error) {
	rows, err := s.bind(tx).ListExpiredCheckpoints(ctx, sqlitedb.ListExpiredCheckpointsParams{Queued: string(runs.Queued), Running: string(runs.Running), Before: stamp(cutoff)})
	if err != nil {
		return nil, err
	}
	expired := make([]ExpiredCheckpoint, len(rows))
	for i, row := range rows {
		expired[i] = ExpiredCheckpoint{RunID: row.ID, JobID: row.JobID}
	}
	return expired, nil
}

// DeleteCheckpoints deletes the checkpoints of the given runs, inside the
// caller's transaction tx, and returns how many it deleted. The caller holds the
// row of the job of every run it names, as LatestCheckpointTx requires, and has
// seen that no job will resume from them.
func (s *Store) DeleteCheckpoints(ctx context.Context, tx *sql.Tx, runIDs []string) (int64, error) {
	list, err := names(runIDs)
	if err != nil {
		return 0, err
	}
	return s.bind(tx).DeleteCheckpoints(ctx, list)
}
