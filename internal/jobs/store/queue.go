package jobstore

import (
	"context"
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// RunnerJob is one run a runner is doing, with the step it is on and the
// last action that step's agent named.
type RunnerJob struct {
	// Runner is the name of the runner that holds the run.
	Runner        string     `json:"runner"`
	RunID         string     `json:"run_id"`
	JobID         string     `json:"job_id"`
	Title         string     `json:"title"`
	Kind          string     `json:"kind"`
	Reviewer      string     `json:"reviewer,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	Step          string     `json:"step,omitempty"`
	StepStartedAt *time.Time `json:"step_started_at,omitempty"`
	Action        string     `json:"action,omitempty"`
	// Pipeline is the job's pipeline. The control plane fills in Agents, the
	// agents its current step runs, from the factory.
	Pipeline string           `json:"pipeline"`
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

// QueuedRun is a run no runner has taken yet, and its job.
type QueuedRun struct {
	Run runstore.Run
	Job Job
}

// Queue lists the queued runs that need one of harnesses, oldest first, each
// with its job. A run whose job is gone is left out.
func (s *Store) Queue(ctx context.Context, harnesses []string) ([]QueuedRun, error) {
	var queue []QueuedRun
	for offset := 0; ; offset += claimPage {
		page, err := s.runs.Queued(ctx, harnesses, claimPage, offset)
		if err != nil {
			return nil, err
		}
		found, err := s.accepted(ctx, page, nil)
		if err != nil {
			return nil, err
		}
		for _, queued := range found {
			queue = append(queue, QueuedRun{Run: queued.run, Job: queued.job})
		}
		if len(page) < claimPage {
			return queue, nil
		}
	}
}
