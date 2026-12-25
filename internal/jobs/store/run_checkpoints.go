package jobstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// ErrNotFound means the run saved no patch.
func (s *Store) RunPatch(ctx context.Context, runID string) ([]byte, error) {
	body, err := s.pool.GetPatch(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, record.ErrNotFound
	}
	return body, err
}

func checkpointOf(ctx context.Context, q queries, runID string) (*runnerv1.Checkpoint, error) {
	row, err := q.GetCheckpoint(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, record.ErrNotFound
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

// ErrNotFound means the run saved no checkpoint.
func (s *Store) RunCheckpoint(ctx context.Context, runID string) (*runnerv1.Checkpoint, error) {
	return checkpointOf(ctx, s.pool, runID)
}

type resumable struct {
	RunID      string
	Checkpoint *runnerv1.Checkpoint
}

// The bool is false when no new run can resume from the checkpoint.
func latestCheckpoint(ctx context.Context, q queries, jobID string) (resumable, bool, error) {
	latest, err := q.GetLatestRun(ctx, jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return resumable{}, false, nil
	}
	if err != nil {
		return resumable{}, false, err
	}
	if status := runs.State(latest.Status); status != runs.Failed && status != runs.TimedOut && status != runs.Waiting {
		return resumable{}, false, nil
	}
	cp, err := checkpointOf(ctx, q, latest.ID)
	if errors.Is(err, record.ErrNotFound) {
		return resumable{}, false, nil
	}
	if err != nil {
		return resumable{}, false, err
	}
	return resumable{RunID: latest.ID, Checkpoint: cp}, true, nil
}

// dropCheckpoints keeps the checkpoint of keepRun when it is not empty. The
// caller holds the job's row.
func dropCheckpoints(ctx context.Context, tx transaction, jobID, keepRun string) error {
	if keepRun == "" {
		return tx.DeleteJobCheckpoints(ctx, jobID)
	}
	return tx.DeleteJobCheckpointsExcept(ctx, sqlitedb.DeleteJobCheckpointsExceptParams{JobID: jobID, Keep: keepRun})
}
