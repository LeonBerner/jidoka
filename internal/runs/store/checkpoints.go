package runstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

// Patch is the change a run saved as a patch. ErrNotFound means it saved none.
func (s *Store) Patch(ctx context.Context, runID string) ([]byte, error) {
	body, err := s.pool.GetPatch(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return body, err
}

func checkpointOf(ctx context.Context, q queries, runID string) (*runnerv1.Checkpoint, error) {
	row, err := q.GetCheckpoint(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	cp := runnerv1.Checkpoint{
		FailedStep: row.FailedStep,
		HeadSHA:    row.HeadSha,
		BaseRef:    row.BaseRef,
		BaseSHA:    row.BaseSha,
		Patch:      row.Patch,
		Worktree:   row.Worktree,
	}
	if row.ControlFiles != "" {
		if err := json.Unmarshal([]byte(row.ControlFiles), &cp.ControlFiles); err != nil {
			return nil, fmt.Errorf("decode stored checkpoint control files: %w", err)
		}
	}
	return &cp, nil
}

// Checkpoint returns the workspace checkpoint saved by a failed run, or
// ErrNotFound when the run saved none.
func (s *Store) Checkpoint(ctx context.Context, runID string) (*runnerv1.Checkpoint, error) {
	return checkpointOf(ctx, s.pool, runID)
}

// Resumable is the latest run of a job and the checkpoint it saved.
type Resumable struct {
	RunID      string
	Checkpoint *runnerv1.Checkpoint
}

func latestCheckpoint(ctx context.Context, q queries, jobID string) (Resumable, bool, error) {
	latest, err := q.GetLatestRun(ctx, jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return Resumable{}, false, nil
	}
	if err != nil {
		return Resumable{}, false, err
	}
	if status := runs.State(latest.Status); status != runs.Failed && status != runs.TimedOut && status != runs.Waiting {
		return Resumable{}, false, nil
	}
	cp, err := checkpointOf(ctx, q, latest.ID)
	if errors.Is(err, ErrNotFound) {
		return Resumable{}, false, nil
	}
	if err != nil {
		return Resumable{}, false, err
	}
	return Resumable{RunID: latest.ID, Checkpoint: cp}, true, nil
}

// LatestCheckpoint returns a job's latest run and its saved checkpoint, when
// that run failed, timed out or waited at a gate and saved one. The bool is
// false when no new run can resume from it.
func (s *Store) LatestCheckpoint(ctx context.Context, jobID string) (Resumable, bool, error) {
	return latestCheckpoint(ctx, s.pool, jobID)
}

// LatestCheckpointTx is LatestCheckpoint inside the caller's transaction tx.
// The caller holds the job's row, which every DropCheckpoints holds too, so
// the checkpoint it finds still exists when the transaction commits.
func (s *Store) LatestCheckpointTx(ctx context.Context, tx *sql.Tx, jobID string) (Resumable, bool, error) {
	return latestCheckpoint(ctx, s.bind(tx), jobID)
}

// DropCheckpoints deletes the checkpoints of a job's runs, inside the
// caller's transaction tx, except the one of keepRun when it is not empty. The
// caller holds the job's row.
func (s *Store) DropCheckpoints(ctx context.Context, tx *sql.Tx, jobID, keepRun string) error {
	queries := s.bind(tx)
	if keepRun == "" {
		return queries.DeleteJobCheckpoints(ctx, jobID)
	}
	return queries.DeleteJobCheckpointsExcept(ctx, sqlitedb.DeleteJobCheckpointsExceptParams{JobID: jobID, Keep: keepRun})
}
