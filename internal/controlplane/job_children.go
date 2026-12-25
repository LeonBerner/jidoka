package controlplane

import (
	"context"
	"strings"
	"unicode/utf8"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func childTriggerOrigin(child jobstore.Job, requestKey string) string {
	if rest, ok := strings.CutPrefix(requestKey, "trigger:"); ok {
		if _, step, ok := strings.Cut(rest, ":"); ok && step != "" {
			return step
		}
	}
	if strings.HasPrefix(requestKey, "on_pr:") {
		return "on_pr"
	}
	if strings.HasPrefix(requestKey, "on_merge:") || child.MergeSHA != "" {
		return "on_merge"
	}
	return ""
}

func (s *Server) childJobs(ctx context.Context, parentID string) ([]*jidokav1.ChildJob, error) {
	children, err := s.linkedJobs(ctx, parentID)
	if err != nil {
		return nil, err
	}
	startedKeys := map[string]bool{}
	requestKeys := make(map[string]string, len(children))
	for _, child := range children {
		key, err := s.store.RequestKey(ctx, child.ID)
		if err != nil {
			return nil, err
		}
		startedKeys[key], requestKeys[child.ID] = true, key
	}
	members, err := s.mergers(ctx, children...)
	if err != nil {
		return nil, err
	}
	var views []*jidokav1.ChildJob
	for _, child := range children {
		history, err := s.runs.ForJob(ctx, child.ID)
		if err != nil {
			return nil, err
		}
		var runnerName, summary, gateStep, gateMessage string
		var startedSteps []string
		if len(history) > 0 {
			latestRun := &history[len(history)-1]
			runnerName = latestRun.Runner
			if latestRun.Report != nil {
				summary = strings.TrimSpace(latestRun.Report.Summary)
			}
			if len(latestRun.Stages) == 0 && (latestRun.Status == runs.Running || latestRun.Status == runs.Queued) {
				startedSteps, err = s.runs.StartedSteps(ctx, latestRun.ID)
				if err != nil {
					return nil, err
				}
			}
		}
		if summary == "" && (child.State == jobs.Failed || child.State == jobs.Cancelled) {
			msg, err := s.store.LatestMessage(ctx, child.ID)
			if err != nil {
				return nil, err
			}
			summary = strings.TrimSpace(msg)
		}
		if child.State == jobs.Waiting && child.Gate != nil {
			gateStep = child.Gate.Step
			gateMessage = strings.TrimSpace(child.Gate.Message)
		}
		waitsForChecks := engine.WaitsForChecks(child)
		view := &jidokav1.ChildJob{
			Id:             child.ID,
			Pipeline:       child.Agent,
			State:          jobStateOf(child.State, anyRunning(history)),
			WaitsForChecks: waitsForChecks,
			Title:          child.Title,
			Runner:         runnerName,
			TriggerOrigin:  childTriggerOrigin(child, requestKeys[child.ID]),
			Summary:        summary,
			GateStep:       gateStep,
			GateMessage:    gateMessage,
			Repo:           child.Repo,
			ParentId:       child.ParentJobID,
			PullRequest:    s.pullRequestMessage(child, members),
		}
		if view.Later, err = s.laterJobs(ctx, child, startedKeys); err != nil {
			return nil, err
		}
		for _, step := range engine.StepStates(s.pipelineStepNames(ctx, child, history), child, history, startedSteps) {
			view.Steps = append(view.Steps, &jidokav1.ChildStep{Name: step.Name, State: stepState(step.State), Duration: millis(step.DurationMillis), Error: step.Error})
		}
		views = append(views, view)
	}
	s.readChecks(ctx, children, func(index int, checks *jidokav1.ChecksSummary) { views[index].Checks = checks })
	return views, nil
}

func effectiveRunsOnFrom(loaded *factory.Factory, job jobstore.Job) []string {
	var pipeline factory.Pipeline
	if loaded != nil {
		pipeline, _ = loaded.Pipeline(job.Agent)
	}
	return engine.EffectiveRunsOn(pipeline, job.RunsOn)
}

func (s *Server) pipelineStepNames(ctx context.Context, job jobstore.Job, history []runstore.Run) []string {
	pipeline, _ := s.engine.FactoryForJob(ctx, job, history).Pipeline(job.Agent)
	var names []string
	for _, step := range pipeline.Steps {
		names = append(names, step.Name)
	}
	return names
}

func pipelineStepsFrom(loaded *factory.Factory, name string, override harness.Override) []stepView {
	if loaded == nil {
		return []stepView{}
	}
	pipeline, ok := loaded.Pipeline(name)
	if !ok {
		return []stepView{}
	}
	return stepViews(loaded, pipeline.WithOverride(override))
}

func truncateUTF8(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

type stepView struct {
	Name   string
	Agents []runnerv1.Agent
}

func stepViews(loaded *factory.Factory, pipeline factory.Pipeline) []stepView {
	steps := make([]stepView, 0, len(pipeline.Steps))
	for _, step := range pipeline.Steps {
		steps = append(steps, stepView{Name: step.Name, Agents: loaded.StepAgents(pipeline.EffectiveStep(step))})
	}
	return steps
}
