package jobstore

import (
	"context"
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// RunnerJob is one run a runner is doing, with the step it is on and the
// last action that step's agent named.
type RunnerJob struct {
	// Runner is the name of the runner that holds the run.
	Runner        string     `json:"runner"`
	RunID         string     `json:"run_id"`
	JobID         string     `json:"ticket_id"`
	Title         string     `json:"title"`
	Kind          string     `json:"kind"`
	Reviewer      string     `json:"reviewer,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	Step          string     `json:"step,omitempty"`
	StepStartedAt *time.Time `json:"step_started_at,omitempty"`
	Action        string     `json:"action,omitempty"`
	// Pipeline is the job's pipeline. The control plane fills in Agents, the
	// agents its current step runs, from the factory.
	Pipeline string           `json:"preset"`
	Harness  string           `json:"harness,omitempty"`
	Model    string           `json:"model,omitempty"`
	Agents   []runnerv1.Agent `json:"agents,omitempty"`
}

// RunningJobs returns every running run with the runner that holds it, oldest
// first. A run whose job is gone is left out.
func (s *Store) RunningJobs(ctx context.Context) ([]RunnerJob, error) {
	running, err := s.runs.Running(ctx)
	if err != nil {
		return nil, err
	}
	var jobs []RunnerJob
	for _, run := range running {
		job, err := s.Job(ctx, run.JobID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, RunnerJob{
			Runner:        run.Runner,
			RunID:         run.RunID,
			JobID:         run.JobID,
			Title:         job.Title,
			Kind:          run.Kind,
			Reviewer:      run.Reviewer,
			StartedAt:     run.StartedAt,
			Step:          run.Step,
			StepStartedAt: run.StepStartedAt,
			Action:        run.Action,
			Pipeline:      job.Agent,
			Harness:       job.Harness,
			Model:         job.Model,
		})
	}
	return jobs, nil
}

// QueuedSpec counts queued agent runs sharing a pipeline and job-level
// harness/model/runs_on overrides.
type QueuedSpec struct {
	Pipeline string
	Harness  string
	Model    string
	RunsOn   []string
	Waiting  int
}

// QueuedSpecs counts the agent runs no runner has taken yet by pipeline and
// job-level harness/model/runs_on overrides. The runs store names the jobs
// with a queued agent run, and the jobs' own table says what each asks for,
// both read in one snapshot. A run whose job is gone is left out.
func (s *Store) QueuedSpecs(ctx context.Context) ([]QueuedSpec, error) {
	specs := []QueuedSpec{}
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		queued, err := s.runs.QueuedAgentJobs(ctx, tx.Tx)
		if err != nil {
			return err
		}
		rows, err := tx.CountQueuedSpecs(ctx, names(queued))
		if err != nil {
			return err
		}
		for _, row := range rows {
			specs = append(specs, QueuedSpec{
				Pipeline: row.Agent,
				Harness:  row.Harness,
				Model:    row.Model,
				RunsOn:   splitLabels(row.RunsOn),
				Waiting:  int(row.Waiting),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return specs, nil
}
