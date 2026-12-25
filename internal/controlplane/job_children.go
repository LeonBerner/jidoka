package controlplane

import (
	"context"
	"strings"
	"unicode/utf8"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/insights"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type jobViews struct {
	current  *current
	callers  apicall.Callers
	store    *jobstore.Store
	runs     *runstore.Store
	insights *insights.Insights
	identity *identity.Store
	engine   *engine.Engine
}

func (v jobViews) childJobs(ctx context.Context, parentID string) ([]*jidokav1.ChildJob, error) {
	linked, err := engine.LinkedJobs{Jobs: v.store}.Below(ctx, parentID, v.callers.Readable)
	if err != nil {
		return nil, err
	}
	children := make([]jobstore.Job, len(linked))
	for index, child := range linked {
		children[index] = child.Job
	}
	members, err := v.mergers(ctx, children...)
	if err != nil {
		return nil, err
	}
	var views []*jidokav1.ChildJob
	for _, child := range linked {
		history, err := v.runs.ForJob(ctx, child.ID)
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
				startedSteps, err = v.runs.StartedSteps(ctx, latestRun.ID)
				if err != nil {
					return nil, err
				}
			}
		}
		if summary == "" && (child.State == jobs.Failed || child.State == jobs.Cancelled) {
			msg, err := v.store.LatestMessage(ctx, child.ID)
			if err != nil {
				return nil, err
			}
			summary = strings.TrimSpace(msg)
		}
		if child.State == jobs.Waiting && child.Gate != nil {
			gateStep = child.Gate.Step
			gateMessage = strings.TrimSpace(child.Gate.Message)
		}
		waitsForChecks := engine.WaitsForChecks(child.Job)
		view := &jidokav1.ChildJob{
			Id:             child.ID,
			Pipeline:       child.Agent,
			State:          jobStateOf(child.State, anyRunning(history)),
			WaitsForChecks: waitsForChecks,
			Title:          child.Title,
			Runner:         runnerName,
			TriggerOrigin:  child.Trigger,
			Summary:        summary,
			GateStep:       gateStep,
			GateMessage:    gateMessage,
			Repo:           child.Repo,
			ParentId:       child.ParentJobID,
			PullRequest:    v.pullRequestMessage(child.Job, members),
		}
		for _, later := range child.LaterJobs {
			view.Later = append(view.Later, &jidokav1.LaterJob{Repo: later.Repo, Title: later.Title, When: later.When, WillNotStart: later.WillNotStart})
		}
		for _, step := range engine.StepStates(v.pipelineStepNames(ctx, child.Job, history), child.Job, history, startedSteps) {
			view.Steps = append(view.Steps, &jidokav1.ChildStep{Name: step.Name, State: stepState(step.State), Duration: millis(step.DurationMillis), Error: step.Error})
		}
		views = append(views, view)
	}
	v.readChecks(ctx, children, func(index int, checks *jidokav1.ChecksSummary) { views[index].Checks = checks })
	return views, nil
}

func effectiveRunsOnFrom(loaded *factory.Factory, job jobstore.Job) []string {
	var pipeline factory.Pipeline
	if loaded != nil {
		pipeline, _ = loaded.Pipeline(job.Agent)
	}
	return engine.EffectiveRunsOn(pipeline, job.RunsOn)
}

func (v jobViews) pipelineStepNames(ctx context.Context, job jobstore.Job, history []runstore.Run) []string {
	pipeline, _ := v.engine.FactoryForJob(ctx, job, history).Pipeline(job.Agent)
	var names []string
	for _, step := range pipeline.Steps {
		names = append(names, step.Name)
	}
	return names
}

func pipelineStepsFrom(loaded *factory.Factory, name string, override contract.Override) []stepView {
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
