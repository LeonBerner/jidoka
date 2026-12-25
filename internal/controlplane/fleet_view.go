package controlplane

import (
	"context"
	"slices"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/fleet"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type fleetView struct {
	Runners []fleet.Runner
	Jobs    map[string][]jobstore.RunnerJob
	Hidden  map[string]int
	Queue   runstore.Queue
}

func (a runnerAPI) fleetView(ctx context.Context) (fleetView, error) {
	runners, err := a.fleet.Runners(ctx)
	if err != nil {
		return fleetView{}, err
	}
	running, err := a.store.RunningJobs(ctx)
	if err != nil {
		return fleetView{}, err
	}
	repos := make([]string, 0, len(running))
	for _, job := range running {
		if !slices.Contains(repos, job.Repo) {
			repos = append(repos, job.Repo)
		}
	}
	readable, err := a.callers.Readable(ctx, repos)
	if err != nil {
		return fleetView{}, err
	}
	jobs, hidden := map[string][]jobstore.RunnerJob{}, map[string]int{}
	for _, job := range running {
		if !readable.Has(job.Repo) {
			hidden[job.Runner]++
			continue
		}
		job.Agents = a.currentAgents(job.Pipeline, job.Step, job.Override)
		jobs[job.Runner] = append(jobs[job.Runner], job)
	}
	queue, err := a.runs.QueueStats(ctx)
	if err != nil {
		return fleetView{}, err
	}
	if queue.Waiting > 0 {
		lacking, err := a.engine.Blocked(ctx, fleet.Online(runners, a.now()))
		if err != nil {
			return fleetView{}, err
		}
		queue.Blocked = blocked(lacking)
	}
	return fleetView{Runners: runners, Jobs: jobs, Hidden: hidden, Queue: queue}, nil
}

func blocked(lacking []fleet.Needs) []runstore.HarnessWait {
	byMissing := map[string]*runstore.HarnessWait{}
	for _, missing := range lacking {
		key := strings.Join(missing.Harnesses, ",") + "|" + strings.Join(missing.Labels, ",") + "|" + missing.Isolation.String()
		if byMissing[key] == nil {
			byMissing[key] = &runstore.HarnessWait{Harnesses: missing.Harnesses, Labels: missing.Labels, Isolation: missing.Isolation}
		}
		byMissing[key].Waiting++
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

func (a runnerAPI) currentAgents(pipelineName, step string, override contract.Override) []runnerv1.Agent {
	loaded := a.current.Settings().Factory
	if loaded == nil {
		return nil
	}
	pipeline, ok := loaded.Pipeline(pipelineName)
	if !ok {
		return nil
	}
	pipeline = pipeline.WithOverride(override)
	for _, candidate := range pipeline.Steps {
		if candidate.Name == step {
			return loaded.StepAgents(pipeline.EffectiveStep(candidate))
		}
	}
	return nil
}
