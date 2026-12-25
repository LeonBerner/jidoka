package jobstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/jidoka/internal/runs"
)

type Completion struct {
	RunID  string
	Status runs.State

	Report     *runnerv1.Report
	Tokens     *int64
	Cost       *float64
	Stages     []runnerv1.StageResult
	Patch      []byte
	FailedStep string
	Checkpoint *runnerv1.Checkpoint
	Change     *runnerv1.Change
	Route      *runnerv1.Route
	Reviews    []runnerv1.Review
	Holdout    *runnerv1.Holdout
}

// JobOf is for the caller to lock the job's row before the run's. ErrNotFound
// means there is no such run.
func (s *Store) JobOf(ctx context.Context, tx *sql.Tx, runID string) (string, error) {
	jobID, err := s.bind(tx).GetRunJob(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return jobID, err
}

// LockRunning holds the run's row until the transaction ends. It returns
// ErrNotFound when there is no such run and ErrNotActive when the run is not
// running. The caller holds the row of the run's job first, and so takes the
// locks in one order everywhere.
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

// The caller of Finish holds the run from LockRunning, and decided the status
// the run ends in, which is c.Status. It returns ErrNotActive when the run
// stopped running meanwhile.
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
		Tokens:     optionalInt(c.Tokens),
		Cost:       optionalFloat(c.Cost),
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
	if len(c.Reviews) > 0 {
		body, err := json.Marshal(c.Reviews)
		if err != nil {
			return err
		}
		params.Reviews = sql.NullString{String: string(body), Valid: true}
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
			Tokens:         optionalInt(stage.Tokens),
			Cost:           optionalFloat(stage.Cost),
			CostUnknown:    flag(stage.CostUnknown),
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

func optionalInt(value *int64) sql.NullInt64 {
	if value == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *value, Valid: true}
}

func optionalFloat(value *float64) sql.NullFloat64 {
	if value == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *value, Valid: true}
}
