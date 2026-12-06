package runstore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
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
}

// Enqueue adds a queued agent run, inside the caller's transaction tx, and
// returns it. The caller holds the row of the job in the same transaction and
// has checked that the job may take a run, so a job that was cancelled a
// moment ago gets none.
func (s *Store) Enqueue(ctx context.Context, tx database.Querier, run NewRun, now time.Time) (Run, error) {
	id, err := randomHex(12)
	if err != nil {
		return Run{}, err
	}
	id = "run_" + id
	if _, err = tx.ExecContext(ctx, `INSERT INTO runs(id,job_id,kind,reviewer,harness,status,resume_from_step,checkpoint_run_id,factory_snapshot,queued_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		id, run.JobID, KindAgent, "", run.Harness, runs.Queued, run.ResumeFromStep, run.CheckpointRunID, run.FactorySnapshot, database.Stamp(now)); err != nil {
		return Run{}, err
	}
	return get(ctx, tx, id)
}

// Queued returns one page of the queued agent runs that need one of these
// harnesses, oldest first.
func (s *Store) Queued(ctx context.Context, harnesses []string, limit, offset int) ([]Run, error) {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(harnesses)), ",")
	arguments := []any{runs.Queued}
	for _, harness := range harnesses {
		arguments = append(arguments, harness)
	}
	rows, err := s.q().QueryContext(ctx, `SELECT `+columns+` FROM runs WHERE status=? AND kind='agent' AND harness IN (`+placeholders+`) ORDER BY seq ASC, id ASC`+fmt.Sprintf(" LIMIT %d OFFSET %d", limit, offset), arguments...)
	if err != nil {
		return nil, err
	}
	return scanAll(rows)
}

// Claim gives a queued run to runner under a lease, inside the caller's
// transaction tx, and marks it started at now. The caller holds the row of the
// run's job in the same transaction, so a cancel that ended the run's job
// commits before it or after it. It returns ErrContended when the run is no
// longer queued.
func (s *Store) Claim(ctx context.Context, tx database.Querier, runID, runner string, leaseUntil, now time.Time) error {
	res, err := tx.ExecContext(ctx, `UPDATE runs SET status=?,runner=?,lease_expires_at=?,started_at=? WHERE id=? AND status=?`, runs.Next(runs.Queued, runs.Claimed{}), runner, database.Stamp(leaseUntil), database.Stamp(now), runID, runs.Queued)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrContended
	}
	return nil
}

// Renew extends a run's lease, inside the caller's transaction tx. The caller
// holds the run, from LockRunning.
func (s *Store) Renew(ctx context.Context, tx database.Querier, runID string, leaseUntil time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE runs SET lease_expires_at=? WHERE id=?`, database.Stamp(leaseUntil), runID)
	return err
}

// ExpireLeases marks running runs whose lease has passed as interrupted.
func (s *Store) ExpireLeases(ctx context.Context) (int64, error) {
	now := database.Stamp(s.now())
	result, err := s.q().ExecContext(ctx, `UPDATE runs SET status=?,ended_at=? WHERE status=? AND lease_expires_at<=?`, runs.Next(runs.Running, runs.LeaseLost{}), now, runs.Running, now)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// StopForJob cancels a job's queued runs and asks its running run to stop,
// inside the caller's transaction tx. The caller holds the job's row, so no
// run of the job becomes active until the transaction ends.
func (s *Store) StopForJob(ctx context.Context, tx database.Querier, jobID string, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status=?,ended_at=? WHERE job_id=? AND status=?`, runs.Next(runs.Queued, runs.Cancel{}), database.Stamp(now), jobID, runs.Queued); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE runs SET cancel_requested_at=? WHERE job_id=? AND status=? AND cancel_requested_at IS NULL`, database.Stamp(now), jobID, runs.Running)
	return err
}

// Queue is the runs no runner has taken yet.
type Queue struct {
	Waiting int
	Oldest  *time.Time
	// Blocked is the waiting runs no online runner can take, because none
	// has the harnesses their agents run. The control plane fills it in.
	Blocked []HarnessWait
}

// HarnessWait is how many queued runs wait for a runner with these harnesses
// and/or host labels.
type HarnessWait struct {
	Harnesses []string
	Labels    []string
	Waiting   int
}

// QueueStats counts the runs no runner has taken yet and dates the oldest.
func (s *Store) QueueStats(ctx context.Context) (Queue, error) {
	var queue Queue
	var oldest sql.NullString
	if err := s.q().QueryRowContext(ctx, `SELECT COUNT(*),MIN(queued_at) FROM runs WHERE status=?`, runs.Queued).Scan(&queue.Waiting, &oldest); err != nil {
		return Queue{}, err
	}
	queue.Oldest = database.ParseTime(oldest)
	return queue, nil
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
	rows, err := s.q().QueryContext(ctx, `SELECT r.runner,r.id,r.job_id,r.kind,r.reviewer,r.started_at,
  COALESCE(p.step,''),p.step_started_at,COALESCE(p.action,'')
  FROM runs r LEFT JOIN run_progress p ON p.run=r.id WHERE r.status=? ORDER BY r.started_at`, runs.Running)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var running []RunningRun
	for rows.Next() {
		var run RunningRun
		var started, stepStarted sql.NullString
		if err := rows.Scan(&run.Runner, &run.RunID, &run.JobID, &run.Kind, &run.Reviewer, &started, &run.Step, &stepStarted, &run.Action); err != nil {
			return nil, err
		}
		run.StepStartedAt = database.ParseTime(stepStarted)
		if at := database.ParseTime(started); at != nil {
			run.StartedAt = *at
		}
		running = append(running, run)
	}
	return running, rows.Err()
}

// RunningOn counts the runs that runner holds in the running state, on tx. It
// implements fleet.Runs.
func (s *Store) RunningOn(ctx context.Context, tx database.Querier, runner string) (int, error) {
	var running int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE runner=? AND status=?`, runner, runs.Running).Scan(&running)
	return running, err
}

// SnapshotsInUse lists the hashes of the factory snapshots that queued or
// running runs were queued with, on tx. It implements factory.Runs, so a prune
// leaves those snapshots alone.
func (s *Store) SnapshotsInUse(ctx context.Context, tx database.Querier) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT factory_snapshot FROM runs WHERE factory_snapshot<>'' AND status IN (?,?)`, runs.Queued, runs.Running)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hashes []string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}
		hashes = append(hashes, hash)
	}
	return hashes, rows.Err()
}
