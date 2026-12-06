package runstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// Patch is the change a run saved as a patch. ErrNotFound means it saved none.
func (s *Store) Patch(ctx context.Context, runID string) ([]byte, error) {
	var body []byte
	err := s.q().QueryRowContext(ctx, `SELECT body FROM run_patches WHERE run=?`, runID).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return body, err
}

func checkpointOf(ctx context.Context, q database.Querier, runID string) (*runnerv1.Checkpoint, error) {
	var cp runnerv1.Checkpoint
	var controlJSON string
	err := q.QueryRowContext(ctx, `SELECT COALESCE(failed_step,''),COALESCE(head_sha,''),COALESCE(base_ref,''),COALESCE(base_sha,''),patch,worktree,COALESCE(control_files,'') FROM run_checkpoints WHERE run=?`, runID).
		Scan(&cp.FailedStep, &cp.HeadSHA, &cp.BaseRef, &cp.BaseSHA, &cp.Patch, &cp.Worktree, &controlJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if controlJSON != "" {
		if err := json.Unmarshal([]byte(controlJSON), &cp.ControlFiles); err != nil {
			return nil, fmt.Errorf("decode stored checkpoint control files: %w", err)
		}
	}
	return &cp, nil
}

// Checkpoint returns the workspace checkpoint saved by a failed run, or
// ErrNotFound when the run saved none.
func (s *Store) Checkpoint(ctx context.Context, runID string) (*runnerv1.Checkpoint, error) {
	return checkpointOf(ctx, s.q(), runID)
}

// Resumable is the latest run of a job and the checkpoint it saved.
type Resumable struct {
	RunID      string
	Checkpoint *runnerv1.Checkpoint
}

func latestCheckpoint(ctx context.Context, q database.Querier, jobID string) (Resumable, bool, error) {
	var runID string
	var status runs.State
	err := q.QueryRowContext(ctx, `SELECT id,status FROM runs WHERE job_id=? ORDER BY seq DESC, id DESC LIMIT 1`, jobID).Scan(&runID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return Resumable{}, false, nil
	}
	if err != nil {
		return Resumable{}, false, err
	}
	if status != runs.Failed && status != runs.TimedOut && status != runs.Waiting {
		return Resumable{}, false, nil
	}
	cp, err := checkpointOf(ctx, q, runID)
	if errors.Is(err, ErrNotFound) {
		return Resumable{}, false, nil
	}
	if err != nil {
		return Resumable{}, false, err
	}
	return Resumable{RunID: runID, Checkpoint: cp}, true, nil
}

// LatestCheckpoint returns a job's latest run and its saved checkpoint, when
// that run failed, timed out or waited at a gate and saved one. The bool is
// false when no new run can resume from it.
func (s *Store) LatestCheckpoint(ctx context.Context, jobID string) (Resumable, bool, error) {
	return latestCheckpoint(ctx, s.q(), jobID)
}

// LatestCheckpointTx is LatestCheckpoint inside the caller's transaction tx.
// The caller holds the job's row, which every DropCheckpoints holds too, so
// the checkpoint it finds still exists when the transaction commits.
func (s *Store) LatestCheckpointTx(ctx context.Context, tx database.Querier, jobID string) (Resumable, bool, error) {
	return latestCheckpoint(ctx, tx, jobID)
}

// DropCheckpoints deletes the checkpoints of a job's runs, inside the
// caller's transaction tx, except the one of keepRun when it is not empty. The
// caller holds the job's row.
func (s *Store) DropCheckpoints(ctx context.Context, tx database.Querier, jobID, keepRun string) error {
	if keepRun == "" {
		_, err := tx.ExecContext(ctx, `DELETE FROM run_checkpoints WHERE run IN (SELECT id FROM runs WHERE job_id=?)`, jobID)
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM run_checkpoints WHERE run IN (SELECT id FROM runs WHERE job_id=? AND id<>?)`, jobID, keepRun)
	return err
}
