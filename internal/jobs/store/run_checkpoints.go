package jobstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/tsune/internal/runs"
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
		Tree:       row.Tree,
	}
	for _, column := range []struct {
		name, body string
		value      any
	}{
		{"control files", row.ControlFiles, &cp.ControlFiles},
		{"start", row.Start, &cp.Start},
		{"allowed secrets", row.AllowedSecrets, &cp.AllowedSecrets},
	} {
		if column.body == "" {
			continue
		}
		if err := json.Unmarshal([]byte(column.body), column.value); err != nil {
			return nil, fmt.Errorf("decode stored checkpoint %s: %w", column.name, err)
		}
	}
	return &cp, nil
}

func checkpointParams(runID string, checkpoint *runnerv1.Checkpoint) (sqlitedb.InsertCheckpointParams, error) {
	params := sqlitedb.InsertCheckpointParams{
		Run:        runID,
		FailedStep: checkpoint.FailedStep,
		HeadSha:    checkpoint.HeadSHA,
		BaseRef:    checkpoint.BaseRef,
		BaseSha:    checkpoint.BaseSHA,
		Patch:      checkpoint.Patch,
		Worktree:   checkpoint.Worktree,
		Tree:       checkpoint.Tree,
	}
	for _, column := range []struct {
		set   bool
		value any
		body  *string
	}{
		{len(checkpoint.ControlFiles) > 0, checkpoint.ControlFiles, &params.ControlFiles},
		{checkpoint.Start != nil, checkpoint.Start, &params.Start},
		{len(checkpoint.AllowedSecrets) > 0, checkpoint.AllowedSecrets, &params.AllowedSecrets},
	} {
		if !column.set {
			continue
		}
		body, err := json.Marshal(column.value)
		if err != nil {
			return params, err
		}
		*column.body = string(body)
	}
	return params, nil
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
