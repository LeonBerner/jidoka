// Package runstore stores runs: the attempts to carry out a job on a runner,
// and what each leaves behind. It owns the runs table and the tables of a
// run's activity events, progress, stages, patch and checkpoint, and no other
// module queries them. The reads in ended.go answer what the insights module
// asks about runs, and it joins them to the jobs in Go.
// The store knows no job. The core in package runs decides what becomes of a
// run; this package records it.
//
// A run's job changes together with the run in some transactions, such as
// claiming and completing a run. The module that owns the jobs opens those
// transactions and calls the methods here that take a tx, so the order in
// which rows are locked stays in one place: the job's row first, then the
// run's. A method that takes a tx says what it needs the caller to hold.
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

// KindAgent is the kind of the runs that carry out a job's steps.
const KindAgent = "agent"

var (
	// ErrNotFound means there is no such run, or it saved no patch or checkpoint.
	ErrNotFound = errors.New("not found")
	// ErrNotActive means the run is not running, so it cannot take what a
	// runner reports.
	ErrNotActive = errors.New("run is not active")
	// ErrInvalidEvents means a batch of run events breaks the rules: too many,
	// malformed, out of sequence, or unlike the events already stored under
	// their numbers. Sending the batch again cannot help.
	ErrInvalidEvents = errors.New("invalid run events")
	// ErrContended means another claim took the run first.
	ErrContended = errors.New("claim contended")
	// ErrNotQueued means the run is no longer queued, because a runner claimed
	// it or it ended, or its queue timeout has not passed.
	ErrNotQueued = errors.New("run is not queued past its queue timeout")
)

// Store is the run data in one database.
type Store struct {
	db       *database.DB
	bind     func(conn) queries
	pool     queries
	now      func() time.Time
	onOutput func(job, run string)
}

// New returns the store of runs in db. The caller opened db and closes it.
func New(db *database.DB) *Store {
	bind := bind(db.Engine())
	return &Store{db: db, bind: bind, pool: bind(db.Pool()), now: time.Now}
}

// SetClock replaces the store's clock. Tests use it.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

// OnOutput calls hook with the IDs of a job and its run after IngestEvents
// commits at least one new event of the run. The store knows no job beyond its
// ID; the hook says only that the run has output to read. hook runs on the
// ingesting goroutine, so it must return quickly. Set it before the store is
// used; it does not synchronise.
func (s *Store) OnOutput(hook func(job, run string)) { s.onOutput = hook }

// Run is one run of a job. Stages is filled only by ForJob.
type Run struct {
	ID       string
	JobID    string
	Kind     string
	Reviewer string
	Harness  string
	Runner   string
	Status   runs.State
	Tokens   *int64
	Cost     *float64
	Report   *runnerv1.Report
	// Route is the route.json the run's agent left, set once the run ends.
	Route  *runnerv1.Route
	Stages []runnerv1.StageResult
	// Patch says the run saved its change as a patch, which Patch reads.
	Patch bool
	// Checkpoint says the run saved a workspace checkpoint for resuming from a failed step.
	Checkpoint bool
	// FailedStep names the step that failed or timed out in this run, if any.
	FailedStep string
	// ResumeFromStep names the step this run resumed from, if it was a checkpoint retry.
	ResumeFromStep string
	// CheckpointRunID is the earlier run whose checkpoint this run resumes from.
	CheckpointRunID string
	// CancelRequested says someone cancelled the run while it was running.
	// It stops at its next heartbeat and its result never moves the job.
	CancelRequested bool
	// FactorySnapshot is the hash of the factory and settings that were current
	// when the run was queued. It is empty for a run queued before snapshots.
	FactorySnapshot string
	// Head is the pull request head a merge gate run judges. Every other run
	// has none.
	Head     string
	QueuedAt *time.Time
	// QueueTimeoutAt is when the run fails its job if no runner has claimed it
	// by then. It is nil for a run that may wait for a runner without limit.
	QueueTimeoutAt *time.Time
	StartedAt      *time.Time
	EndedAt        *time.Time
}

// newRun reads a run from what the queries return. Every query that lists
// runs returns the same columns, so each of its row types converts to
// GetRunRow.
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

// Get returns a run, or ErrNotFound.
func (s *Store) Get(ctx context.Context, id string) (Run, error) { return get(ctx, s.pool, id) }

// GetTx is Get inside the caller's transaction tx.
func (s *Store) GetTx(ctx context.Context, tx *sql.Tx, id string) (Run, error) {
	return get(ctx, s.bind(tx), id)
}

// ForJob lists a job's runs with their stages, oldest first.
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

// Stages lists a run's steps' results, in the order of the pipeline's steps: the stage at
// index i is step i.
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
