package jobstore

import (
	"context"
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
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

// RunningJobs returns every running run with the runner that holds it, oldest
// first. A run whose ticket is gone is left out.
func (s *Store) RunningJobs(ctx context.Context) ([]RunnerJob, error) {
	running, err := s.runs.Running(ctx)
	if err != nil {
		return nil, err
	}
	var jobs []RunnerJob
	for _, run := range running {
		ticket, err := s.Ticket(ctx, run.JobID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, RunnerJob{
			Runner:        run.Runner,
			RunID:         run.RunID,
			TicketID:      run.JobID,
			Title:         ticket.Title,
			Kind:          run.Kind,
			Reviewer:      run.Reviewer,
			StartedAt:     run.StartedAt,
			Step:          run.Step,
			StepStartedAt: run.StepStartedAt,
			Action:        run.Action,
			Preset:        ticket.Agent,
			Harness:       ticket.Harness,
			Model:         ticket.Model,
		})
	}
	return jobs, nil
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
	rows, err := s.q().QueryContext(ctx, `SELECT t.agent,COALESCE(t.harness,''),COALESCE(t.model,''),COALESCE(t.runs_on,''),COUNT(*) FROM runs r JOIN tickets t ON t.id=r.job_id WHERE r.status=? AND r.kind=? GROUP BY t.agent,COALESCE(t.harness,''),COALESCE(t.model,''),COALESCE(t.runs_on,'')`, runs.Queued, runstore.KindAgent)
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
