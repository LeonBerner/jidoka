// Package runstore stores runs: the attempts to carry out a job on a runner,
// and what each leaves behind. It owns the runs table and the tables of a
// run's activity events, progress, stages, patch and checkpoint, and no other
// module writes them. Package tickets still reads them in joins with its jobs:
// QueuedSpecs in queue.go (until #123 moves the jobs), and the ledger and the
// stats in ledger.go and stats.go (until #120 moves them to the insights
// module). Those reads are the known exceptions, and those two issues remove them.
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
)

// KindAgent is the kind of the runs that carry out a job's steps.
const KindAgent = "agent"

var (
	// ErrNotFound means there is no such run, or it saved no patch or checkpoint.
	ErrNotFound = errors.New("not found")
	// ErrNotActive means the run is not running, so it cannot take what a
	// runner reports.
	ErrNotActive = errors.New("run is not active")
	// ErrContended means another claim took the run first.
	ErrContended = errors.New("claim contended")
)

// Store is the run data in one database.
type Store struct {
	db  *database.DB
	now func() time.Time
}

// New returns the store of runs in db. The caller opened db and closes it.
func New(db *database.DB) *Store { return &Store{db: db, now: time.Now} }

// SetClock replaces the store's clock. Tests use it.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func (s *Store) q() database.Querier { return s.db.Q() }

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
	Stages   []runnerv1.StageResult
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
	StartedAt       *time.Time
	EndedAt         *time.Time
}

const columns = `id,job_id,kind,reviewer,harness,runner,status,tokens,cost,report,started_at,ended_at,
  EXISTS(SELECT 1 FROM run_patches WHERE run_patches.run=runs.id),
  EXISTS(SELECT 1 FROM run_checkpoints WHERE run_checkpoints.run=runs.id),
  COALESCE(failed_step,''),COALESCE(resume_from_step,''),COALESCE(checkpoint_run_id,''),
  cancel_requested_at IS NOT NULL,COALESCE(factory_snapshot,'')`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Run, error) {
	var run Run
	var tokens sql.NullInt64
	var cost sql.NullFloat64
	var report, started, ended sql.NullString
	if err := row.Scan(&run.ID, &run.JobID, &run.Kind, &run.Reviewer, &run.Harness, &run.Runner, &run.Status, &tokens, &cost, &report, &started, &ended, &run.Patch, &run.Checkpoint, &run.FailedStep, &run.ResumeFromStep, &run.CheckpointRunID, &run.CancelRequested, &run.FactorySnapshot); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Run{}, ErrNotFound
		}
		return Run{}, err
	}
	if tokens.Valid {
		run.Tokens = &tokens.Int64
	}
	if cost.Valid {
		run.Cost = &cost.Float64
	}
	if report.Valid {
		run.Report = &runnerv1.Report{}
		if err := json.Unmarshal([]byte(report.String), run.Report); err != nil {
			return Run{}, fmt.Errorf("decode stored report: %w", err)
		}
	}
	run.StartedAt, run.EndedAt = database.ParseTime(started), database.ParseTime(ended)
	return run, nil
}

func scanAll(rows *sql.Rows) ([]Run, error) {
	found := []Run{}
	for rows.Next() {
		run, err := scan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		found = append(found, run)
	}
	return found, errors.Join(rows.Err(), rows.Close())
}

func get(ctx context.Context, q database.Querier, id string) (Run, error) {
	return scan(q.QueryRowContext(ctx, `SELECT `+columns+` FROM runs WHERE id=?`, id))
}

// Get returns a run, or ErrNotFound.
func (s *Store) Get(ctx context.Context, id string) (Run, error) { return get(ctx, s.q(), id) }

// GetTx is Get inside the caller's transaction tx.
func (s *Store) GetTx(ctx context.Context, tx database.Querier, id string) (Run, error) {
	return get(ctx, tx, id)
}

// ForJob lists a job's runs with their stages, oldest first.
func (s *Store) ForJob(ctx context.Context, jobID string) ([]Run, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT `+columns+` FROM runs WHERE job_id=? ORDER BY seq, id`, jobID)
	if err != nil {
		return nil, err
	}
	found, err := scanAll(rows)
	if err != nil {
		return nil, err
	}
	stages, err := s.q().QueryContext(ctx, `SELECT run,name,kind,state,outcome,tokens,cost,cost_unknown,duration_millis,error,agents FROM run_stages
	  WHERE run IN (SELECT id FROM runs WHERE job_id=?) ORDER BY run,position`, jobID)
	if err != nil {
		return nil, err
	}
	defer stages.Close()
	byRun := map[string][]runnerv1.StageResult{}
	for stages.Next() {
		var run string
		var stage runnerv1.StageResult
		var tokens sql.NullInt64
		var cost sql.NullFloat64
		var costUnknown int
		var agents string
		if err := stages.Scan(&run, &stage.Name, &stage.Kind, &stage.State, &stage.Outcome, &tokens, &cost, &costUnknown, &stage.DurationMillis, &stage.Error, &agents); err != nil {
			return nil, err
		}
		stage.CostUnknown = costUnknown != 0
		if agents != "" {
			// A stage's agents are a display aid, so an unreadable list shows none.
			_ = json.Unmarshal([]byte(agents), &stage.Agents)
		}
		if tokens.Valid {
			stage.Tokens = &tokens.Int64
		}
		if cost.Valid {
			stage.Cost = &cost.Float64
		}
		byRun[run] = append(byRun[run], stage)
	}
	for index := range found {
		found[index].Stages = byRun[found[index].ID]
	}
	return found, stages.Err()
}

func randomHex(bytes int) (string, error) {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
