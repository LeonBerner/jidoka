// Package runstore stores runs and what each leaves behind. It knows no job:
// the core in package runs decides what becomes of a run, and this package
// records it.
//
// A run's job changes together with the run in some transactions, such as
// claiming and completing a run. The module that owns the jobs opens those
// transactions and calls the methods here that take a tx. So the order in which
// rows are locked stays in one place: the job's row first, then the run's. A
// method that takes a tx says what it needs the caller to hold.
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
	// ErrNotFound means there is no such run, or it saved no patch or checkpoint.
	ErrNotFound  = errors.New("not found")
	ErrNotActive = errors.New("run is not active")
	// ErrInvalidEvents means a batch of run events breaks the rules: too many,
	// malformed, out of sequence, or unlike the events already stored under
	// their numbers. Sending the batch again cannot help.
	ErrInvalidEvents = errors.New("invalid run events")
	// ErrContended means another claim took the run first.
	ErrContended = errors.New("claim contended")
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

// OnOutput calls hook with the IDs of a job and its run after IngestEvents
// commits at least one new event of the run. The store knows no job beyond its
// ID. The hook says only that the run has output to read. hook runs on the
// goroutine that ingests the events, so it must return quickly. Set it before
// the store is used. It does not synchronise.
func (s *Store) OnOutput(hook func(job, run string)) { s.onOutput = hook }

// Stages is filled only by ForJob.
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
	Checkpoint      bool
	FailedStep      string
	ResumeFromStep  string
	CheckpointRunID string
	// CancelRequested says someone cancelled the run while it ran. It stops at
	// its next heartbeat and its result never moves the job.
	CancelRequested bool
	// FactorySnapshot is the hash of the factory and settings that were current
	// when the run was queued. It is empty for a run queued before snapshots.
	FactorySnapshot string
	// Head is the pull request head a merge gate run judges. Every other run
	// has none.
	Head string
	// Home is the project's home repository as the run got it. It is empty for a
	// run that got none.
	Home     Home
	QueuedAt *time.Time
	// QueueTimeoutAt is when the run fails its job if no runner claimed it by
	// then. It is nil for a run that may wait for a runner without limit.
	QueueTimeoutAt *time.Time
	StartedAt      *time.Time
	EndedAt        *time.Time
}

// Home is a home repository at the commit a run got.
type Home struct {
	Repo string
	SHA  string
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

// Reviews lists the reviews each of a job's runs reported, oldest run first. A
// run that reported none is left out.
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
