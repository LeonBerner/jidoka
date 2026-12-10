package controlplane

import (
	"context"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/fleet"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// fleetView is every runner, the jobs each holds with the agents their steps
// run, and the queue with the runs no online runner can take. The runners come
// from the fleet and the jobs and the queue from the run data, and this is
// where they meet.
type fleetView struct {
	Runners []fleet.Runner
	// Jobs are the running jobs by runner name, oldest first. Only the names in
	// Runners are read, so the jobs of a runner removed meanwhile drop out.
	Jobs  map[string][]jobstore.RunnerJob
	Queue runstore.Queue
}

func (s *Server) fleetView(ctx context.Context) (fleetView, error) {
	runners, err := s.fleet.Runners(ctx)
	if err != nil {
		return fleetView{}, err
	}
	running, err := s.store.RunningJobs(ctx)
	if err != nil {
		return fleetView{}, err
	}
	jobs := map[string][]jobstore.RunnerJob{}
	for _, job := range running {
		job.Agents = s.currentAgents(job.Pipeline, job.Step, job.Harness, job.Model)
		jobs[job.Runner] = append(jobs[job.Runner], job)
	}
	queue, err := s.runs.QueueStats(ctx)
	if err != nil {
		return fleetView{}, err
	}
	if queue.Waiting > 0 {
		specs, err := s.store.QueuedSpecs(ctx)
		if err != nil {
			return fleetView{}, err
		}
		queue.Blocked = s.blocked(runners, specs)
	}
	return fleetView{Runners: runners, Jobs: jobs, Queue: queue}, nil
}

// blocked groups the queued runs that no online runner can take by what they
// wait for: harnesses, host labels and isolation. specs counts the queued runs
// by pipeline and job-level overrides.
func (s *Server) blocked(runners []fleet.Runner, specs []jobstore.QueuedSpec) []runstore.HarnessWait {
	online := fleet.Online(runners, s.now())
	byMissing := map[string]*runstore.HarnessWait{}
	for _, spec := range specs {
		missing := engine.WaitingFor(s.state().factory, online, spec.Pipeline, spec.Harness, spec.Model, spec.RunsOn)
		if missing.Count() == 0 {
			continue
		}
		key := strings.Join(missing.Harnesses, ",") + "|" + strings.Join(missing.Labels, ",") + "|" + missing.Isolation.String()
		if byMissing[key] == nil {
			byMissing[key] = &runstore.HarnessWait{Harnesses: missing.Harnesses, Labels: missing.Labels, Isolation: missing.Isolation}
		}
		byMissing[key].Waiting += spec.Waiting
	}
	keys := make([]string, 0, len(byMissing))
	for key := range byMissing {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	waits := make([]runstore.HarnessWait, 0, len(keys))
	for _, key := range keys {
		waits = append(waits, *byMissing[key])
	}
	return waits
}

// currentAgents names the agents a running job's current step runs.
func (s *Server) currentAgents(pipelineName, step, harnessName, model string) []runnerv1.Agent {
	loaded := s.state().factory
	if loaded == nil {
		return nil
	}
	pipeline, ok := loaded.Pipeline(pipelineName)
	if !ok {
		return nil
	}
	pipeline = pipeline.WithOverride(harnessName, model)
	for _, candidate := range pipeline.Steps {
		if candidate.Name == step {
			return loaded.StepAgents(pipeline.EffectiveStep(candidate))
		}
	}
	return nil
}
