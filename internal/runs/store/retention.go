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
	// CheckpointsBefore: a finished run that ended before it loses its
	// checkpoint.
	CheckpointsBefore time.Time
	// ProtectedJobs keep all their runs' blobs, such as the jobs still working
	// or waiting at a gate. A run of a job that has a queued or running run keeps
	// them too.
	ProtectedJobs []string
	// KeepCheckpoints are runs whose checkpoint a job will still resume from.
	KeepCheckpoints []string
}

// PruneResult reports how many rows PruneBlobs deleted from each table.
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

// PruneBlobs deletes the aged payload blobs (activity events, patches,
// progress and checkpoints) of finished runs, inside the caller's transaction
// tx, keeping the runs and their stages. The caller names the jobs and runs
// that keep theirs. Neither list may be so long that the engine cannot bind it.
func (s *Store) PruneBlobs(ctx context.Context, tx database.Querier, p Pruning) (PruneResult, error) {
	blobs, blobArgs := expired(p.BlobsBefore, p.ProtectedJobs, nil)
	checkpoints, checkpointArgs := expired(p.CheckpointsBefore, p.ProtectedJobs, p.KeepCheckpoints)

	var result PruneResult
	for _, target := range []struct {
		query string
		args  []any
		count *int64
	}{
		{`DELETE FROM run_activity_events WHERE run IN (` + blobs + `)`, blobArgs, &result.ActivityEvents},
		{`DELETE FROM run_patches WHERE run IN (` + blobs + `)`, blobArgs, &result.Patches},
		{`DELETE FROM run_progress WHERE run IN (` + blobs + `)`, blobArgs, &result.Progress},
		{`DELETE FROM run_checkpoints WHERE run IN (` + checkpoints + `)`, checkpointArgs, &result.Checkpoints},
	} {
		res, err := tx.ExecContext(ctx, target.query, target.args...)
		if err != nil {
			return result, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return result, err
		}
		*target.count = n
	}
	return result, nil
}

// expired selects the runs that ended before cutoff and are free to prune: not
// of a protected job or of a job that still has an active run, and not one of
// keep.
func expired(cutoff time.Time, protected, keep []string) (string, []any) {
	query := `SELECT r.id FROM runs r
  WHERE r.status NOT IN (?,?)
    AND r.ended_at IS NOT NULL
    AND r.ended_at < ?`
	args := []any{runs.Queued, runs.Running, database.Stamp(cutoff)}
	if len(protected) > 0 {
		query += `
    AND r.job_id NOT IN (` + placeholders(len(protected)) + `)`
		args = append(args, toAny(protected)...)
	}
	if len(keep) > 0 {
		query += `
    AND r.id NOT IN (` + placeholders(len(keep)) + `)`
		args = append(args, toAny(keep)...)
	}
	query += `
    AND NOT EXISTS (
      SELECT 1 FROM runs ar WHERE ar.job_id = r.job_id AND ar.status IN (?,?)
    )`
	return query, append(args, runs.Queued, runs.Running)
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func toAny(values []string) []any {
	converted := make([]any, len(values))
	for i, value := range values {
		converted[i] = value
	}
	return converted
}
