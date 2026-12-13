package runstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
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
	// Change is what the job's branch held beyond the commit it started from,
	// or nil when the runner measured nothing.
	Change *runnerv1.Change
	// Route is the route.json the run's agent left, or nil when it left none.
	Route *runnerv1.Route
	// Holdout is the held-out tests an eval job's merge gate run ran, or nil.
	Holdout *runnerv1.Holdout
}

// JobOf returns the job a run belongs to, inside the caller's transaction tx,
// or ErrNotFound. The caller needs it to lock the job's row before the run's.
func (s *Store) JobOf(ctx context.Context, tx *sql.Tx, runID string) (string, error) {
	jobID, err := s.bind(tx).GetRunJob(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return jobID, err
}

// LockRunning locks a run's row until the transaction tx ends, and returns what
// the run lifecycle reads of it. It returns ErrNotFound when there is no such
// run and ErrNotActive when the run is not running. The caller holds the row of
// the run's job first, and so takes the locks in one order everywhere.
func (s *Store) LockRunning(ctx context.Context, tx *sql.Tx, runID string) (runs.Run, error) {
	row, err := s.bind(tx).LockRun(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return runs.Run{}, ErrNotFound
	}
	if err != nil {
		return runs.Run{}, err
	}
	if runs.State(row.Status) != runs.Running {
		return runs.Run{}, ErrNotActive
	}
	return runs.Run{State: runs.Running, CancelRequested: row.CancelRequestedAt.Valid}, nil
}

// Finish records a run's end inside the caller's transaction tx: its status
// and result, then the patch, checkpoint and stages it saved. The caller holds
// the run from LockRunning, and has decided the status the run ends in, which
// is c.Status. It returns ErrNotActive when the run stopped running meanwhile.
func (s *Store) Finish(ctx context.Context, tx *sql.Tx, c Completion, now time.Time) error {
	var report sql.NullString
	if c.Report != nil {
		body, err := json.Marshal(c.Report)
		if err != nil {
			return err
		}
		report = sql.NullString{String: string(body), Valid: true}
	}
	params := sqlitedb.FinishRunParams{
		Status:     string(c.Status),
		Tokens:     nullInt(c.Tokens),
		Cost:       nullFloat(c.Cost),
		Report:     report,
		FailedStep: c.FailedStep,
		EndedAt:    stamp(now),
		ID:         c.RunID,
		FromStatus: string(runs.Running),
	}
	if change := c.Change; change != nil {
		params.BaseSha = change.BaseSHA
		params.FilesChanged = sql.NullInt64{Int64: int64(change.Files), Valid: true}
		params.Additions = sql.NullInt64{Int64: int64(change.Additions), Valid: true}
		params.Deletions = sql.NullInt64{Int64: int64(change.Deletions), Valid: true}
	}
	if c.Route != nil {
		body, err := json.Marshal(c.Route)
		if err != nil {
			return err
		}
		params.Route = sql.NullString{String: string(body), Valid: true}
	}
	if c.Holdout != nil {
		body, err := json.Marshal(c.Holdout)
		if err != nil {
			return err
		}
		params.Holdout = sql.NullString{String: string(body), Valid: true}
	}
	queries := s.bind(tx)
	finished, err := queries.FinishRun(ctx, params)
	if err != nil {
		return err
	}
	if finished == 0 {
		return ErrNotActive
	}
	if len(c.Patch) > 0 {
		if err = queries.InsertPatch(ctx, sqlitedb.InsertPatchParams{Run: c.RunID, Body: c.Patch}); err != nil {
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
		if err = queries.InsertCheckpoint(ctx, sqlitedb.InsertCheckpointParams{
			Run:          c.RunID,
			FailedStep:   checkpoint.FailedStep,
			HeadSha:      checkpoint.HeadSHA,
			BaseRef:      checkpoint.BaseRef,
			BaseSha:      checkpoint.BaseSHA,
			Patch:        checkpoint.Patch,
			Worktree:     checkpoint.Worktree,
			ControlFiles: controlJSON,
		}); err != nil {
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
		// A step that never ran has no start, and a runner that reports none leaves it NULL.
		var startedAt sql.NullString
		if !stage.StartedAt.IsZero() {
			startedAt = stamp(stage.StartedAt)
		}
		if err = queries.InsertStage(ctx, sqlitedb.InsertStageParams{
			Run:            c.RunID,
			Position:       int64(position),
			Name:           stage.Name,
			Kind:           stage.Kind,
			State:          stage.State,
			Outcome:        stage.Outcome,
			Tokens:         nullInt(stage.Tokens),
			Cost:           nullFloat(stage.Cost),
			CostUnknown:    boolToInt(stage.CostUnknown),
			DurationMillis: stage.DurationMillis,
			Error:          stage.Error,
			Agents:         agents,
			StartedAt:      startedAt,
		}); err != nil {
			return err
		}
	}
	return nil
}

// nullInt is a nullable number as its column stores it.
func nullInt(value *int64) sql.NullInt64 {
	if value == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *value, Valid: true}
}

// nullFloat is a nullable number as its column stores it.
func nullFloat(value *float64) sql.NullFloat64 {
	if value == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *value, Valid: true}
}
