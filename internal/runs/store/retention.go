package runstore

import (
	"context"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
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
// stages. The caller names the jobs that keep theirs. The list may not be so
// long that the engine cannot bind it. No run resumes from these blobs, so the
// caller need not hold the jobs' rows.
func (s *Store) PruneBlobs(ctx context.Context, tx database.Querier, p Pruning) (PruneResult, error) {
	query := `SELECT r.id FROM runs r
  WHERE r.status NOT IN (?,?)
    AND r.ended_at IS NOT NULL
    AND r.ended_at < ?`
	args := []any{runs.Queued, runs.Running, database.Stamp(p.BlobsBefore)}
	if len(p.ProtectedJobs) > 0 {
		query += `
    AND r.job_id NOT IN (` + placeholders(len(p.ProtectedJobs)) + `)`
		args = append(args, toAny(p.ProtectedJobs)...)
	}
	query += `
    AND NOT EXISTS (
      SELECT 1 FROM runs ar WHERE ar.job_id = r.job_id AND ar.status IN (?,?)
    )`
	args = append(args, runs.Queued, runs.Running)

	var result PruneResult
	for _, target := range []struct {
		table string
		count *int64
	}{
		{"run_activity_events", &result.ActivityEvents},
		{"run_patches", &result.Patches},
		{"run_progress", &result.Progress},
	} {
		res, err := tx.ExecContext(ctx, `DELETE FROM `+target.table+` WHERE run IN (`+query+`)`, args...)
		if err != nil {
			return result, err
		}
		if *target.count, err = res.RowsAffected(); err != nil {
			return result, err
		}
	}
	return result, nil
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
func (s *Store) ExpiredCheckpoints(ctx context.Context, tx database.Querier, cutoff time.Time) ([]ExpiredCheckpoint, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id, r.job_id FROM runs r
  JOIN run_checkpoints c ON c.run = r.id
  WHERE r.status NOT IN (?,?)
    AND r.ended_at IS NOT NULL
    AND r.ended_at < ?
    AND NOT EXISTS (
      SELECT 1 FROM runs ar WHERE ar.job_id = r.job_id AND ar.status IN (?,?)
    )`, runs.Queued, runs.Running, database.Stamp(cutoff), runs.Queued, runs.Running)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var expired []ExpiredCheckpoint
	for rows.Next() {
		var c ExpiredCheckpoint
		if err := rows.Scan(&c.RunID, &c.JobID); err != nil {
			return nil, err
		}
		expired = append(expired, c)
	}
	return expired, rows.Err()
}

// DeleteCheckpoints deletes the checkpoints of the given runs, inside the
// caller's transaction tx, and returns how many it deleted. The caller holds the
// row of the job of every run it names, as LatestCheckpointTx requires, and has
// seen that no job will resume from them.
func (s *Store) DeleteCheckpoints(ctx context.Context, tx database.Querier, runIDs []string) (int64, error) {
	if len(runIDs) == 0 {
		return 0, nil
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM run_checkpoints WHERE run IN (`+placeholders(len(runIDs))+`)`, toAny(runIDs)...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func toAny(values []string) []any {
	converted := make([]any, len(values))
	for i, value := range values {
		converted[i] = value
	}
	return converted
}
