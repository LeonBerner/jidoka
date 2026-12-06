package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func (s *Server) poll(w http.ResponseWriter, r *http.Request, tokenName string) {
	var request runnerv1.PollRequest
	if !decodeJSON(w, r, maxRequestBytes, &request) {
		return
	}
	labels, err := config.NormalizeLabels(request.Labels)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("labels: %w", err))
		return
	}
	if err := s.fleet.RecordRunner(r.Context(), tokenName, request.Kind, request.Harnesses, labels, request.Slots, request.Probed); err != nil {
		writeRunError(w, err)
		return
	}
	run, err := s.engine.Assign(r.Context(), tokenName, request.Harnesses, labels, request.Probed)
	if err != nil {
		writeRunError(w, err)
		return
	}
	if run == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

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

// blocked groups the queued runs that no online runner can take by the
// harnesses and host labels they wait for. specs counts the queued runs by
// pipeline and job-level overrides.
func (s *Server) blocked(runners []fleet.Runner, specs []jobstore.QueuedSpec) []runstore.HarnessWait {
	online := s.onlineRunners(runners)
	byMissing := map[string]*runstore.HarnessWait{}
	for _, spec := range specs {
		missingH, missingL := waitingForFrom(s.state().factory, online, spec.Pipeline, spec.Harness, spec.Model, spec.RunsOn)
		if len(missingH) == 0 && len(missingL) == 0 {
			continue
		}
		key := strings.Join(missingH, ",") + "|" + strings.Join(missingL, ",")
		if byMissing[key] == nil {
			byMissing[key] = &runstore.HarnessWait{Harnesses: missingH, Labels: missingL}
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

// waitingForFrom names the harnesses and runs_on labels that keep every online
// runner from taking a job of this pipeline and job-level overrides. Both are
// empty when an online runner can take one, when no runner is online, or when
// the pipeline is gone, since such a job is claimed only to fail.
func waitingForFrom(loaded *factory.Factory, online []fleet.Runner, pipelineName, harnessName, model string, jobRunsOn []string) (missingH, missingL []string) {
	if loaded == nil {
		return nil, nil
	}
	pipeline, ok := loaded.Pipeline(pipelineName)
	if !ok {
		return nil, nil
	}
	needsHarnesses := loaded.Needs(pipeline.WithOverride(harnessName, model))
	needsLabels := engine.EffectiveRunsOn(pipeline, jobRunsOn)
	return missingRequirements(online, needsHarnesses, needsLabels)
}

// missingHarnesses names the harnesses in needs that the closest online runner
// lacks.
func missingHarnesses(online []fleet.Runner, needs []string) []string {
	missingH, _ := missingRequirements(online, needs, nil)
	return missingH
}

// missingRequirements names the harnesses and host labels that the closest
// online runner lacks, the fewest total missing items (preferring runners with
// fewer missing labels on a tie). Both are nil when an online runner satisfies
// every requirement, or when no runner is online. A runner that did not report
// its harnesses, such as a Kubernetes runner, may have any harness, but must
// still advertise every required runs_on label.
func missingRequirements(online []fleet.Runner, needsHarnesses, needsLabels []string) (fewestH, fewestL []string) {
	bestTotal := -1
	for _, runner := range online {
		var missingL []string
		for _, label := range needsLabels {
			if !slices.Contains(runner.Labels, label) {
				missingL = append(missingL, label)
			}
		}
		var missingH []string
		if runner.Probed {
			for _, name := range needsHarnesses {
				if !slices.Contains(runner.Harnesses, name) {
					missingH = append(missingH, name)
				}
			}
		}
		total := len(missingH) + len(missingL)
		if total == 0 {
			return nil, nil
		}
		if bestTotal < 0 || total < bestTotal || (total == bestTotal && len(missingL) < len(fewestL)) {
			bestTotal = total
			fewestH = missingH
			fewestL = missingL
		}
	}
	return fewestH, fewestL
}

// ownsRun checks that the run was given to this runner, so one runner cannot
// report on, or stop, another's work.
func (s *Server) ownsRun(w http.ResponseWriter, r *http.Request, tokenName string) bool {
	run, err := s.runs.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeRunError(w, err)
		return false
	}
	if run.Runner != tokenName {
		writeError(w, http.StatusForbidden, fmt.Errorf("run %s belongs to another runner", run.ID))
		return false
	}
	return true
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request, tokenName string) {
	if !s.ownsRun(w, r, tokenName) {
		return
	}
	if err := s.fleet.TouchRunner(r.Context(), tokenName); err != nil {
		writeRunError(w, err)
		return
	}
	cancel, err := s.engine.Heartbeat(r.Context(), r.PathValue("id"))
	if err != nil {
		writeRunError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runnerv1.HeartbeatResponse{Cancel: cancel})
}

// runToken gives a runner a new GitHub token for one of its own active runs.
func (s *Server) runToken(w http.ResponseWriter, r *http.Request, tokenName string) {
	if !s.ownsRun(w, r, tokenName) {
		return
	}
	token, err := s.engine.RunToken(r.Context(), r.PathValue("id"))
	if errors.Is(err, engine.ErrNoGitHubApp) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeRunError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runnerv1.RefreshedToken{Token: token})
}

func (s *Server) ingestEvents(w http.ResponseWriter, r *http.Request, tokenName string) {
	if !s.ownsRun(w, r, tokenName) {
		return
	}
	var batch runnerv1.RunEventBatch
	if !decodeJSON(w, r, runnerv1.MaxRunEventBatchBytes, &batch) {
		return
	}
	cursor, err := s.runs.IngestEvents(r.Context(), r.PathValue("id"), batch.Events)
	if err != nil {
		if errors.Is(err, runstore.ErrNotActive) || errors.Is(err, runstore.ErrNotFound) {
			writeRunError(w, err)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, runnerv1.RunEventPage{Cursor: cursor})
}

func (s *Server) complete(w http.ResponseWriter, r *http.Request, tokenName string) {
	if !s.ownsRun(w, r, tokenName) {
		return
	}
	var completion runnerv1.Completion
	// A completion can carry a saved patch and failure checkpoint, base64 in JSON.
	if !decodeJSON(w, r, maxRequestBytes+3*runnerv1.MaxPatchBytes, &completion) {
		return
	}
	if err := s.engine.Complete(r.Context(), r.PathValue("id"), completion); err != nil {
		// The runner retries a failed completion until it succeeds, so the job
		// shows as running meanwhile. Say why here, where someone can fix it.
		if status := runErrorStatus(err); status >= http.StatusInternalServerError {
			fmt.Fprintf(s.log, "jidoka: run %s finished, but recording it failed and the runner will retry: %v\n", r.PathValue("id"), err)
		}
		writeRunError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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

func writeRunError(w http.ResponseWriter, err error) {
	writeError(w, runErrorStatus(err), err)
}

func runErrorStatus(err error) int {
	switch {
	case errors.Is(err, runstore.ErrNotActive):
		return http.StatusConflict
	case errors.Is(err, runstore.ErrNotFound), errors.Is(err, jobstore.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, engine.ErrInvalidCompletion):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}
