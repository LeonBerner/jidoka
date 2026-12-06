package runstore

import (
	"context"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// ActiveCount counts a job's queued and running runs, inside the caller's
// transaction tx. A job's active runs only grow while the caller holds the
// job's row, so the count stays true until the transaction ends.
func (s *Store) ActiveCount(ctx context.Context, tx database.Querier, jobID string) (int, error) {
	var active int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE job_id=? AND status IN (?,?)`, jobID, runs.Queued, runs.Running).Scan(&active)
	return active, err
}

// ActiveAgentJobs returns the jobs that have a queued or running agent run,
// inside the caller's transaction tx.
func (s *Store) ActiveAgentJobs(ctx context.Context, tx database.Querier) (map[string]bool, error) {
	return jobSet(ctx, tx, `SELECT DISTINCT job_id FROM runs WHERE kind=? AND status IN (?,?)`, KindAgent, runs.Queued, runs.Running)
}

// RunningJobIDs returns the jobs that have a run running.
func (s *Store) RunningJobIDs(ctx context.Context) (map[string]bool, error) {
	return s.RunningJobIDsTx(ctx, s.q())
}

// RunningJobIDsTx is RunningJobIDs inside the caller's transaction tx.
func (s *Store) RunningJobIDsTx(ctx context.Context, tx database.Querier) (map[string]bool, error) {
	return jobSet(ctx, tx, `SELECT DISTINCT job_id FROM runs WHERE status=?`, runs.Running)
}

func jobSet(ctx context.Context, q database.Querier, query string, arguments ...any) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		jobs[id] = true
	}
	return jobs, rows.Err()
}

// AgentRunsSince counts a job's agent runs from the run with ID since on, that
// run included.
func (s *Store) AgentRunsSince(ctx context.Context, jobID, since string) (int, error) {
	var count int
	err := s.q().QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE job_id=? AND kind=? AND seq>=(SELECT seq FROM runs WHERE id=?)`, jobID, KindAgent, since).Scan(&count)
	return count, err
}

// DeleteForJob removes every run of a job and everything they saved, inside
// the caller's transaction tx. The caller holds the job's row and has checked
// that no run of it is active.
func (s *Store) DeleteForJob(ctx context.Context, tx database.Querier, jobID string) error {
	for _, stmt := range []string{
		`DELETE FROM run_activity_events WHERE run IN (SELECT id FROM runs WHERE job_id=?)`,
		`DELETE FROM run_progress WHERE run IN (SELECT id FROM runs WHERE job_id=?)`,
		`DELETE FROM run_stages WHERE run IN (SELECT id FROM runs WHERE job_id=?)`,
		`DELETE FROM run_patches WHERE run IN (SELECT id FROM runs WHERE job_id=?)`,
		`DELETE FROM run_checkpoints WHERE run IN (SELECT id FROM runs WHERE job_id=?)`,
		`DELETE FROM runs WHERE job_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, jobID); err != nil {
			return err
		}
	}
	return nil
}
