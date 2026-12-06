package runstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// Completion is what a runner reported when a run ended, and what the store
// records of it.
type Completion struct {
	RunID  string
	Status runs.State

	Report *runnerv1.Report
	Tokens *int64
	Cost   *float64
	Stages []runnerv1.StageResult
	// Patch is the change the run saved because it could not push it.
	Patch []byte
	// FailedStep names the step that failed or timed out, if any.
	FailedStep string
	// Checkpoint is the workspace snapshot captured when a step after checkout failed.
	Checkpoint *runnerv1.Checkpoint
}

// JobOf returns the job a run belongs to, inside the caller's transaction tx,
// or ErrNotFound. The caller needs it to lock the job's row before the run's.
func (s *Store) JobOf(ctx context.Context, tx database.Querier, runID string) (string, error) {
	var jobID string
	err := tx.QueryRowContext(ctx, `SELECT job_id FROM runs WHERE id=?`, runID).Scan(&jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return jobID, err
}

// LockRunning reads a run and locks its row until the transaction tx ends. It
// returns ErrNotFound when there is no such run and ErrNotActive when the run
// is not running. The caller holds the row of the run's job first, and so
// takes the locks in one order everywhere.
func (s *Store) LockRunning(ctx context.Context, tx database.Querier, runID string) (Run, error) {
	run, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM runs WHERE id=?`+s.db.ForUpdate(), runID))
	if err != nil {
		return Run{}, err
	}
	if run.Status != runs.Running {
		return Run{}, ErrNotActive
	}
	return run, nil
}

// Finish records a run's end inside the caller's transaction tx: its status
// and result, then the patch, checkpoint and stages it saved. The caller holds
// the run from LockRunning, and has decided the status the run ends in, which
// is c.Status. It returns ErrNotActive when the run stopped running meanwhile.
func (s *Store) Finish(ctx context.Context, tx database.Querier, c Completion, now time.Time) error {
	var report any
	if c.Report != nil {
		body, err := json.Marshal(c.Report)
		if err != nil {
			return err
		}
		report = string(body)
	}
	res, err := tx.ExecContext(ctx, `UPDATE runs SET status=?,tokens=?,cost=?,report=?,failed_step=?,ended_at=? WHERE id=? AND status=?`, c.Status, c.Tokens, c.Cost, report, c.FailedStep, database.Stamp(now), c.RunID, runs.Running)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotActive
	}
	if len(c.Patch) > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO run_patches(run,body) VALUES(?,?)`, c.RunID, c.Patch); err != nil {
			return err
		}
	}
	if checkpoint := c.Checkpoint; checkpoint != nil {
		controlJSON := ""
		if len(checkpoint.ControlFiles) > 0 {
			body, err := json.Marshal(checkpoint.ControlFiles)
			if err != nil {
				return err
			}
			controlJSON = string(body)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO run_checkpoints(run,failed_step,head_sha,base_ref,base_sha,patch,worktree,control_files) VALUES(?,?,?,?,?,?,?,?)`,
			c.RunID, checkpoint.FailedStep, checkpoint.HeadSHA, checkpoint.BaseRef, checkpoint.BaseSHA, checkpoint.Patch, checkpoint.Worktree, controlJSON); err != nil {
			return err
		}
	}
	for position, stage := range c.Stages {
		agents := ""
		if len(stage.Agents) > 0 {
			body, err := json.Marshal(stage.Agents)
			if err != nil {
				return err
			}
			agents = string(body)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO run_stages(run,position,name,kind,state,outcome,tokens,cost,cost_unknown,duration_millis,error,agents) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			c.RunID, position, stage.Name, stage.Kind, stage.State, stage.Outcome, stage.Tokens, stage.Cost, boolToInt(stage.CostUnknown), stage.DurationMillis, stage.Error, agents); err != nil {
			return err
		}
	}
	return nil
}
