package runstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/runs/store/internal/sqlitedb"
)

// NewRun is a run to queue.
type NewRun struct {
	JobID string
	// Harness is the harness a runner needs to take the run.
	Harness string
	// ResumeFromStep and CheckpointRunID say where the run starts, when it
	// resumes an earlier run's checkpoint. Empty starts afresh.
	ResumeFromStep  string
	CheckpointRunID string
	// FactorySnapshot is the hash of the factory snapshot the run is promised.
	FactorySnapshot string
	// Head makes the run a merge gate run, which judges this pull request
	// head. Empty for every other run.
	Head string
	// QueueTimeout is how long the run may wait for a runner before it fails
	// its job. Zero waits without limit.
	QueueTimeout time.Duration
}

// Enqueue adds a queued agent run, inside the caller's transaction tx, and
// returns it. The caller holds the row of the job in the same transaction and
// has checked that the job may take a run, so a job that was cancelled a
// moment ago gets none.
func (s *Store) Enqueue(ctx context.Context, tx *sql.Tx, run NewRun, now time.Time) (Run, error) {
	id, err := randomHex(12)
	if err != nil {
		return Run{}, err
	}
	id = "run_" + id
	var timeoutAt sql.NullString
	if run.QueueTimeout > 0 {
		timeoutAt = stamp(now.Add(run.QueueTimeout))
	}
	queries := s.bind(tx)
	if err = queries.InsertRun(ctx, sqlitedb.InsertRunParams{
		ID:              id,
		JobID:           run.JobID,
		Kind:            KindAgent,
		Harness:         run.Harness,
		Status:          string(runs.Queued),
		ResumeFromStep:  run.ResumeFromStep,
		CheckpointRunID: run.CheckpointRunID,
		FactorySnapshot: run.FactorySnapshot,
		HeadSha:         run.Head,
		QueuedAt:        stamp(now),
		QueueTimeoutAt:  timeoutAt,
	}); err != nil {
		return Run{}, err
	}
	return get(ctx, queries, id)
}

// Queued returns one page of the queued agent runs that need one of these
// harnesses, oldest first.
func (s *Store) Queued(ctx context.Context, harnesses []string, limit, offset int) ([]Run, error) {
	wanted, err := names(harnesses)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.ListQueuedRuns(ctx, sqlitedb.ListQueuedRunsParams{
		Status:     string(runs.Queued),
		Harnesses:  wanted,
		PageLimit:  int64(limit),
		PageOffset: int64(offset),
	})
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
	return found, nil
}

// Claim gives a queued run to runner under a lease, inside the caller's
// transaction tx, and marks it started at now. The caller holds the row of the
// run's job in the same transaction, so a cancel that ended the run's job
// commits before it or after it. It returns ErrContended when the run is no
// longer queued.
func (s *Store) Claim(ctx context.Context, tx *sql.Tx, runID, runner string, leaseUntil, now time.Time) error {
	claimed, err := s.bind(tx).ClaimRun(ctx, sqlitedb.ClaimRunParams{
		Status:         string(runs.Next(runs.Queued, runs.Claimed{})),
		Runner:         runner,
		LeaseExpiresAt: stamp(leaseUntil),
		StartedAt:      stamp(now),
		ID:             runID,
		FromStatus:     string(runs.Queued),
	})
	if err != nil {
		return err
	}
	if claimed == 0 {
		return ErrContended
	}
	return nil
}

// QueuedFor returns a job's queued run, and false when it has none.
func (s *Store) QueuedFor(ctx context.Context, jobID string) (Run, bool, error) {
	row, err := s.pool.GetQueuedRun(ctx, sqlitedb.GetQueuedRunParams{JobID: jobID, Status: string(runs.Queued)})
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, false, nil
	}
	if err != nil {
		return Run{}, false, err
	}
	run, err := newRun(sqlitedb.GetRunRow(row))
	return run, err == nil, err
}

// TimeOut ends a queued run whose queue timeout passed by now, inside the
// caller's transaction tx. The caller holds the row of the run's job, as a
// claim does, so of a claim and a timeout of the same run the one that
// commits second finds the run gone from the queue. It returns ErrNotQueued
// when the run is no longer queued, or its queue timeout has not passed.
func (s *Store) TimeOut(ctx context.Context, tx *sql.Tx, runID string, now time.Time) error {
	ended, err := s.bind(tx).TimeOutQueuedRun(ctx, sqlitedb.TimeOutQueuedRunParams{
		Status:     string(runs.Next(runs.Queued, runs.QueueTimedOut{})),
		EndedAt:    stamp(now),
		ID:         runID,
		FromStatus: string(runs.Queued),
		Now:        stamp(now),
	})
	if err != nil {
		return err
	}
	if ended == 0 {
		return ErrNotQueued
	}
	return nil
}

// Renew extends a run's lease, inside the caller's transaction tx. The caller
// holds the run, from LockRunning.
func (s *Store) Renew(ctx context.Context, tx *sql.Tx, runID string, leaseUntil time.Time) error {
	return s.bind(tx).RenewLease(ctx, sqlitedb.RenewLeaseParams{LeaseExpiresAt: stamp(leaseUntil), ID: runID})
}

// Expired lists the running runs whose lease ran out, oldest first.
func (s *Store) Expired(ctx context.Context) ([]Run, error) {
	rows, err := s.pool.ListExpiredRuns(ctx, sqlitedb.ListExpiredRunsParams{Status: string(runs.Running), Now: stamp(s.now())})
	if err != nil {
		return nil, err
	}
	expired := make([]Run, 0, len(rows))
	for _, row := range rows {
		run, err := newRun(sqlitedb.GetRunRow(row))
		if err != nil {
			return nil, err
		}
		expired = append(expired, run)
	}
	return expired, nil
}

// Expire ends a running run whose lease ran out in status, inside the caller's
// transaction tx. The caller holds the run from LockRunning, and has decided
// the status, which runs.Decide gives a lost lease. It returns ErrNotActive
// when the run's runner renewed the lease meanwhile.
func (s *Store) Expire(ctx context.Context, tx *sql.Tx, runID string, status runs.State, now time.Time) error {
	expired, err := s.bind(tx).ExpireRun(ctx, sqlitedb.ExpireRunParams{
		Status:     string(status),
		EndedAt:    stamp(now),
		ID:         runID,
		FromStatus: string(runs.Running),
		Now:        stamp(now),
	})
	if err != nil {
		return err
	}
	if expired == 0 {
		return ErrNotActive
	}
	return nil
}

// StopForJob cancels a job's queued runs and asks its running run to stop,
// inside the caller's transaction tx. The caller holds the job's row, so no
// run of the job becomes active until the transaction ends.
func (s *Store) StopForJob(ctx context.Context, tx *sql.Tx, jobID string, now time.Time) error {
	queries := s.bind(tx)
	if err := queries.CancelQueuedRuns(ctx, sqlitedb.CancelQueuedRunsParams{
		Status:     string(runs.Next(runs.Queued, runs.Cancel{})),
		EndedAt:    stamp(now),
		JobID:      jobID,
		FromStatus: string(runs.Queued),
	}); err != nil {
		return err
	}
	return queries.RequestRunStop(ctx, sqlitedb.RequestRunStopParams{
		CancelRequestedAt: stamp(now),
		JobID:             jobID,
		Status:            string(runs.Running),
	})
}

// Queue is the runs no runner has taken yet.
type Queue struct {
	Waiting int
	Oldest  *time.Time
	// Blocked is the waiting runs no online runner can take, because none
	// has the harnesses, host labels or isolation they need. The control
	// plane fills it in.
	Blocked []HarnessWait
}

// HarnessWait is how many queued runs wait for a runner with these harnesses,
// host labels and isolation. Isolation is IsolationNone when the runs do not
// wait for it.
type HarnessWait struct {
	Harnesses []string
	Labels    []string
	Isolation runnerv1.Isolation
	Waiting   int
}

// QueueStats counts the runs no runner has taken yet and dates the oldest.
func (s *Store) QueueStats(ctx context.Context) (Queue, error) {
	row, err := s.pool.GetQueueStats(ctx, string(runs.Queued))
	if err != nil {
		return Queue{}, err
	}
	return Queue{Waiting: int(row.Waiting), Oldest: database.ParseTime(sql.NullString{String: row.Oldest, Valid: row.Oldest != ""})}, nil
}

// RunningRun is a run a runner holds, with the step it is on and the last
// action that step's agent named.
type RunningRun struct {
	// Runner is the name of the runner that holds the run.
	Runner        string
	RunID         string
	JobID         string
	Kind          string
	Reviewer      string
	StartedAt     time.Time
	Step          string
	StepStartedAt *time.Time
	Action        string
}

// Running returns every running run with the runner that holds it, oldest
// first.
func (s *Store) Running(ctx context.Context) ([]RunningRun, error) {
	rows, err := s.pool.ListRunning(ctx, string(runs.Running))
	if err != nil {
		return nil, err
	}
	var running []RunningRun
	for _, row := range rows {
		run := RunningRun{
			Runner:        row.Runner,
			RunID:         row.ID,
			JobID:         row.JobID,
			Kind:          row.Kind,
			Reviewer:      row.Reviewer,
			Step:          row.Step.String,
			StepStartedAt: database.ParseTime(row.StepStartedAt),
			Action:        row.Action.String,
		}
		if at := database.ParseTime(row.StartedAt); at != nil {
			run.StartedAt = *at
		}
		running = append(running, run)
	}
	return running, nil
}

// RunningOn counts the runs that runner holds in the running state, on tx. It
// implements fleet.Runs.
func (s *Store) RunningOn(ctx context.Context, tx *sql.Tx, runner string) (int, error) {
	running, err := s.bind(tx).CountRunningOn(ctx, sqlitedb.CountRunningOnParams{Runner: runner, Status: string(runs.Running)})
	return int(running), err
}

// ActiveSnapshots lists the hashes of the factory snapshots that queued or
// running runs were queued with, on tx. The jobs store reports them to the
// factory's prunes, with the snapshots its eval jobs keep.
func (s *Store) ActiveSnapshots(ctx context.Context, tx *sql.Tx) ([]string, error) {
	return s.bind(tx).ListSnapshotsInUse(ctx, sqlitedb.ListSnapshotsInUseParams{Queued: string(runs.Queued), Running: string(runs.Running)})
}
