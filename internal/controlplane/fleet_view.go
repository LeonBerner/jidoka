package controlplane

import (
	"context"
	"slices"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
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
	online := s.onlineRunners(runners)
	byMissing := map[string]*runstore.HarnessWait{}
	for _, spec := range specs {
		missing := waitingForFrom(s.state().factory, online, spec.Pipeline, spec.Harness, spec.Model, spec.RunsOn)
		if missing.count() == 0 {
			continue
		}
		key := strings.Join(missing.harnesses, ",") + "|" + strings.Join(missing.labels, ",") + "|" + missing.isolation.String()
		if byMissing[key] == nil {
			byMissing[key] = &runstore.HarnessWait{Harnesses: missing.harnesses, Labels: missing.labels, Isolation: missing.isolation}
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

// onlineRunners keeps the runners that made contact recently.
func (s *Server) onlineRunners(runners []fleet.Runner) []fleet.Runner {
	var online []fleet.Runner
	for _, runner := range runners {
		if s.now().Sub(runner.LastContact) < runnerWindow {
			online = append(online, runner)
		}
	}
	return online
}

// needs is what a run asks of a runner: the harnesses its agents run, the host
// labels of its runs_on, and the least isolation its pipeline names. What a
// runner lacks of them is a needs too, empty when it lacks nothing.
type needs struct {
	harnesses []string
	labels    []string
	isolation runnerv1.Isolation
}

// count is how many things n names.
func (n needs) count() int {
	count := len(n.harnesses) + len(n.labels)
	if n.isolation != runnerv1.IsolationNone {
		count++
	}
	return count
}

// lackedBy is what runner lacks of n. A runner that did not report its
// harnesses, such as a Kubernetes runner, may have any harness, but must still
// advertise every label and give enough isolation.
func (n needs) lackedBy(runner fleet.Runner) needs {
	var lacks needs
	for _, label := range n.labels {
		if !slices.Contains(runner.Labels, label) {
			lacks.labels = append(lacks.labels, label)
		}
	}
	if runner.Probed {
		for _, name := range n.harnesses {
			if !slices.Contains(runner.Harnesses, name) {
				lacks.harnesses = append(lacks.harnesses, name)
			}
		}
	}
	if !runner.Isolation.Covers(n.isolation) {
		lacks.isolation = n.isolation
	}
	return lacks
}

// waitingForFrom is what keeps every online runner from taking a job of this
// pipeline and job-level overrides. It is empty when an online runner can take
// one, when no runner is online, or when the pipeline is gone, since such a
// job is claimed only to fail.
func waitingForFrom(loaded *factory.Factory, online []fleet.Runner, pipelineName, harnessName, model string, jobRunsOn []string) needs {
	if loaded == nil {
		return needs{}
	}
	pipeline, ok := loaded.Pipeline(pipelineName)
	if !ok {
		return needs{}
	}
	return missingRequirements(online, needs{
		harnesses: loaded.Needs(pipeline.WithOverride(harnessName, model)),
		labels:    engine.EffectiveRunsOn(pipeline, jobRunsOn),
		isolation: pipeline.Isolation,
	})
}

// missingRequirements is what the closest online runner lacks of want: the
// runner that lacks the fewest things, preferring one that lacks fewer labels
// on a tie. It is empty when an online runner has everything, or when no
// runner is online.
func missingRequirements(online []fleet.Runner, want needs) needs {
	var fewest needs
	best := -1
	for _, runner := range online {
		lacks := want.lackedBy(runner)
		total := lacks.count()
		if total == 0 {
			return needs{}
		}
		if best < 0 || total < best || (total == best && len(lacks.labels) < len(fewest.labels)) {
			best, fewest = total, lacks
		}
	}
	return fewest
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
