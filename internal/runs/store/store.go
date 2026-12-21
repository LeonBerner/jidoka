// Package runstore stores runs and what each leaves behind.
package runstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

const KindAgent = "agent"

var (
	ErrNotFound  = errors.New("not found")
	ErrNotActive = errors.New("run is not active")
	// ErrInvalidEvents means a batch of run events breaks the rules: too many,
	// malformed, out of sequence, or unlike the events already stored under
	// their numbers. Sending the batch again cannot help.
	ErrInvalidEvents = errors.New("invalid run events")
	ErrContended     = errors.New("claim contended")
	// ErrNotQueued means the run is no longer queued, because a runner claimed
	// it or it ended, or its queue timeout did not end yet.
	ErrNotQueued = errors.New("run is not queued past its queue timeout")
)

type Store struct {
	db       *database.DB
	bind     func(conn) queries
	pool     queries
	now      func() time.Time
	onOutput func(job, run string)
}

func New(db *database.DB) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), now: time.Now}
}

func (s *Store) SetClock(now func() time.Time) { s.now = now }

// OnOutput sets a hook that runs on the goroutine that ingests the events, so
// it must return quickly. Set it before the store is used: it does not
// synchronise.
func (s *Store) OnOutput(hook func(job, run string)) { s.onOutput = hook }

// Stages is filled only by ForJob.
type Run struct {
	ID              string
	JobID           string
	Kind            string
	Reviewer        string
	Harness         string
	Runner          string
	Status          runs.State
	Tokens          *int64
	Cost            *float64
	Report          *runnerv1.Report
	Route           *runnerv1.Route
	Stages          []runnerv1.StageResult
	Patch           bool
	Checkpoint      bool
	FailedStep      string
	ResumeFromStep  string
	CheckpointRunID string
	CancelRequested bool
	FactorySnapshot string
	Head            string
	Home            Home
	QueuedAt        *time.Time
	QueueTimeoutAt  *time.Time
	StartedAt       *time.Time
	EndedAt         *time.Time
}

type Home struct {
	Repo string
	SHA  string
}

// Every query that lists runs returns the same columns, so each of its row
// types converts to GetRunRow.
func newRun(row sqlitedb.GetRunRow) (Run, error) {
	run := Run{
		ID:              row.ID,
		JobID:           row.JobID,
		Kind:            row.Kind,
		Reviewer:        row.Reviewer,
		Harness:         row.Harness,
		Runner:          row.Runner,
		Status:          runs.State(row.Status),
		Patch:           row.HasPatch != 0,
		Checkpoint:      row.HasCheckpoint != 0,
		FailedStep:      row.FailedStep,
		ResumeFromStep:  row.ResumeFromStep,
		CheckpointRunID: row.CheckpointRunID,
		CancelRequested: row.CancelRequestedAt.Valid,
		FactorySnapshot: row.FactorySnapshot,
		Head:            row.HeadSha,
		Home:            Home{Repo: row.HomeRepo, SHA: row.HomeSha},
		QueuedAt:        database.ParseTime(row.QueuedAt),
		QueueTimeoutAt:  database.ParseTime(row.QueueTimeoutAt),
		StartedAt:       database.ParseTime(row.StartedAt),
		EndedAt:         database.ParseTime(row.EndedAt),
	}
	if row.Tokens.Valid {
		run.Tokens = &row.Tokens.Int64
	}
	if row.Cost.Valid {
		run.Cost = &row.Cost.Float64
	}
	if row.Report.Valid {
		run.Report = &runnerv1.Report{}
		if err := json.Unmarshal([]byte(row.Report.String), run.Report); err != nil {
			return Run{}, fmt.Errorf("decode stored report: %w", err)
		}
	}
	if row.Route.Valid {
		run.Route = &runnerv1.Route{}
		if err := json.Unmarshal([]byte(row.Route.String), run.Route); err != nil {
			return Run{}, fmt.Errorf("decode stored route: %w", err)
		}
	}
	return run, nil
}

func get(ctx context.Context, q queries, id string) (Run, error) {
	row, err := q.GetRun(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNotFound
	}
	if err != nil {
		return Run{}, err
	}
	return newRun(row)
}

func (s *Store) Get(ctx context.Context, id string) (Run, error) { return get(ctx, s.pool, id) }

func (s *Store) GetTx(ctx context.Context, tx *sql.Tx, id string) (Run, error) {
	return get(ctx, s.bind(tx), id)
}

func (s *Store) ForJob(ctx context.Context, jobID string) ([]Run, error) {
	rows, err := s.pool.ListJobRuns(ctx, jobID)
	if err != nil {
		return nil, err
	}
	found := make([]Run, 0, len(rows))
	for _, row := range rows {
		run, err := newRun(sqlitedb.GetRunRow(row))
		if err != nil {
			return nil, err
		}
		found = append(found, run)
	}
	stages, err := s.pool.ListJobRunStages(ctx, jobID)
	if err != nil {
		return nil, err
	}
	byRun := map[string][]runnerv1.StageResult{}
	for _, row := range stages {
		byRun[row.Run] = append(byRun[row.Run], toStage(row))
	}
	for index := range found {
		found[index].Stages = byRun[found[index].ID]
	}
	return found, nil
}

func (s *Store) Reviews(ctx context.Context, jobID string) ([][]runnerv1.Review, error) {
	rows, err := s.pool.ListJobReviews(ctx, jobID)
	if err != nil {
		return nil, err
	}
	byRun := make([][]runnerv1.Review, len(rows))
	for i, row := range rows {
		if err := json.Unmarshal([]byte(row.String), &byRun[i]); err != nil {
			return nil, fmt.Errorf("decode stored reviews: %w", err)
		}
	}
	return byRun, nil
}

// The stage at index i is the pipeline's step i.
func (s *Store) Stages(ctx context.Context, runID string) ([]runnerv1.StageResult, error) {
	rows, err := s.pool.ListRunStages(ctx, runID)
	if err != nil {
		return nil, err
	}
	stages := make([]runnerv1.StageResult, len(rows))
	for i, row := range rows {
		stages[i] = toStage(sqlitedb.ListJobRunStagesRow(row))
	}
	return stages, nil
}

func toStage(row sqlitedb.ListJobRunStagesRow) runnerv1.StageResult {
	stage := runnerv1.StageResult{
		Name:           row.Name,
		Kind:           row.Kind,
		State:          row.State,
		Outcome:        row.Outcome,
		CostUnknown:    row.CostUnknown != 0,
		DurationMillis: row.DurationMillis,
		Error:          row.Error,
	}
	if started := database.ParseTime(row.StartedAt); started != nil {
		stage.StartedAt = *started
	}
	if row.Agents != "" {
		// A stage's agents are a display aid, so an unreadable list shows none.
		_ = json.Unmarshal([]byte(row.Agents), &stage.Agents)
	}
	if row.Tokens.Valid {
		stage.Tokens = &row.Tokens.Int64
	}
	if row.Cost.Valid {
		stage.Cost = &row.Cost.Float64
	}
	return stage
}

func randomHex(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func boolToInt(v bool) int64 {
	if v {
		return 1
	}
	return 0
}
