package tickets

import (
	"context"
	"database/sql"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// RunnerJob is one run a runner is doing, with the step it is on and the
// last action that step's agent named.
type RunnerJob struct {
	// Runner is the name of the runner that holds the run.
	Runner        string     `json:"runner"`
	RunID         string     `json:"run_id"`
	TicketID      string     `json:"ticket_id"`
	Title         string     `json:"title"`
	Kind          string     `json:"kind"`
	Reviewer      string     `json:"reviewer,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	Step          string     `json:"step,omitempty"`
	StepStartedAt *time.Time `json:"step_started_at,omitempty"`
	Action        string     `json:"action,omitempty"`
	// Preset is the job's preset. The control plane fills in Agents, the
	// agents its current step runs, from the factory.
	Preset  string           `json:"preset"`
	Harness string           `json:"harness,omitempty"`
	Model   string           `json:"model,omitempty"`
	Agents  []runnerv1.Agent `json:"agents,omitempty"`
}

// Queue is the runs no runner has taken yet.
type Queue struct {
	Waiting int        `json:"waiting"`
	Oldest  *time.Time `json:"oldest_queued_at,omitempty"`
	// Blocked is the waiting runs no online runner can take, because none
	// has the harnesses their agents run. The control plane fills it in.
	Blocked []HarnessWait `json:"blocked,omitempty"`
}

// HarnessWait is how many queued runs wait for a runner with these harnesses
// and/or host labels.
type HarnessWait struct {
	Harnesses []string `json:"harnesses,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	Waiting   int      `json:"waiting"`
}

// RunningOn counts the runs that runner holds in the running state, on tx.
func (s *Store) RunningOn(ctx context.Context, tx database.Querier, runner string) (int, error) {
	var running int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE runner=? AND status=?`, runner, runs.Running).Scan(&running)
	return running, err
}

// RunningJobs returns every running run with the runner that holds it, oldest
// first.
func (s *Store) RunningJobs(ctx context.Context) ([]RunnerJob, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT r.runner,r.id,r.ticket_id,t.title,t.agent,COALESCE(t.harness,''),COALESCE(t.model,''),r.kind,r.reviewer,r.started_at,
  COALESCE(p.step,''),p.step_started_at,COALESCE(p.action,'')
  FROM runs r JOIN tickets t ON t.id=r.ticket_id LEFT JOIN run_progress p ON p.run=r.id WHERE r.status=? ORDER BY r.started_at`, runs.Running)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []RunnerJob
	for rows.Next() {
		var job RunnerJob
		var started, stepStarted sql.NullString
		if err := rows.Scan(&job.Runner, &job.RunID, &job.TicketID, &job.Title, &job.Preset, &job.Harness, &job.Model, &job.Kind, &job.Reviewer, &started, &job.Step, &stepStarted, &job.Action); err != nil {
			return nil, err
		}
		job.StepStartedAt = database.ParseTime(stepStarted)
		if at := database.ParseTime(started); at != nil {
			job.StartedAt = *at
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

// Queue counts the runs no runner has taken yet and dates the oldest.
func (s *Store) Queue(ctx context.Context) (Queue, error) {
	var queue Queue
	var oldest sql.NullString
	if err := s.q().QueryRowContext(ctx, `SELECT COUNT(*),MIN(queued_at) FROM runs WHERE status=?`, runs.Queued).Scan(&queue.Waiting, &oldest); err != nil {
		return Queue{}, err
	}
	queue.Oldest = database.ParseTime(oldest)
	return queue, nil
}

// QueuedSpec counts queued agent runs sharing a preset and ticket-level
// harness/model/runs_on overrides.
type QueuedSpec struct {
	Preset  string
	Harness string
	Model   string
	RunsOn  []string
	Waiting int
}

// QueuedSpecs counts the agent runs no runner has taken yet by preset and
// ticket-level harness/model/runs_on overrides.
func (s *Store) QueuedSpecs(ctx context.Context) ([]QueuedSpec, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT t.agent,COALESCE(t.harness,''),COALESCE(t.model,''),COALESCE(t.runs_on,''),COUNT(*) FROM runs r JOIN tickets t ON t.id=r.ticket_id WHERE r.status=? AND r.kind=? GROUP BY t.agent,COALESCE(t.harness,''),COALESCE(t.model,''),COALESCE(t.runs_on,'')`, runs.Queued, RunKindAgent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	specs := []QueuedSpec{}
	for rows.Next() {
		var spec QueuedSpec
		var runsOn string
		if err := rows.Scan(&spec.Preset, &spec.Harness, &spec.Model, &runsOn, &spec.Waiting); err != nil {
			return nil, err
		}
		spec.RunsOn = splitLabels(runsOn)
		specs = append(specs, spec)
	}
	return specs, rows.Err()
}
