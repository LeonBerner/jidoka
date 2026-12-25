package jobstore

import (
	"context"
	"errors"

	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

func (s *Store) RunningJobs(ctx context.Context) ([]record.RunnerJob, error) {
	running, err := s.RunningRuns(ctx)
	if err != nil {
		return nil, err
	}
	var jobs []record.RunnerJob
	for _, run := range running {
		job, err := s.Job(ctx, run.JobID)
		if errors.Is(err, record.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, record.RunnerJob{
			Runner:        run.Runner,
			RunID:         run.RunID,
			JobID:         run.JobID,
			Repo:          job.Repo,
			Title:         job.Title,
			Kind:          run.Kind,
			Reviewer:      run.Reviewer,
			StartedAt:     run.StartedAt,
			Step:          run.Step,
			StepStartedAt: run.StepStartedAt,
			Action:        run.Action,
			Pipeline:      job.Agent,
			AgentOptions:  job.AgentOptions,
		})
	}
	return jobs, nil
}

func (s *Store) Queue(ctx context.Context, harnesses []string) ([]record.QueuedRun, error) {
	var queue []record.QueuedRun
	for offset := 0; ; offset += claimPage {
		page, err := s.queuedRuns(ctx, harnesses, claimPage, offset)
		if err != nil {
			return nil, err
		}
		found, err := s.accepted(ctx, page, nil)
		if err != nil {
			return nil, err
		}
		for _, queued := range found {
			queue = append(queue, record.QueuedRun{Run: queued.run, Job: queued.job})
		}
		if len(page) < claimPage {
			return queue, nil
		}
	}
}
