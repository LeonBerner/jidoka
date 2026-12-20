package controlplane

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

const maxGateReasonBytes = 1024

var errGateUnresumable = errors.New("gate cannot be resumed")

type childStepView struct {
	Name           string
	State          string
	DurationMillis int64
	Error          string
}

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

// held says the child's pull request waits for a person, so a merge step that
// succeeded was held, not done.
func buildChildSteps(pipeline []stepView, child jobstore.Job, history []runstore.Run, started []string, held bool) []childStepView {
	if len(history) == 0 {
		if len(pipeline) == 0 {
			return nil
		}
		steps := make([]childStepView, 0, len(pipeline))
		for _, step := range pipeline {
			steps = append(steps, childStepView{Name: step.Name, State: "pending"})
		}
		return steps
	}

	// The runs before and after a gate are one logical execution.
	start := len(history) - 1
	for start > 0 && history[start].ResumeFromStep != "" && history[start-1].Status == runs.Waiting {
		start--
	}
	group := history[start:]

	order := make([]string, 0)
	seen := make(map[string]childStepView)
	put := func(step childStepView) {
		if _, ok := seen[step.Name]; !ok {
			order = append(order, step.Name)
		}
		seen[step.Name] = step
	}

	for idx, run := range group {
		isContinuation := idx > 0 && run.ResumeFromStep != ""
		isLast := idx == len(group)-1
		going := run.Status == runs.Running || run.Status == runs.Queued
		if isContinuation {
			for name, existing := range seen {
				if existing.State == runnerv1.StageWaiting {
					existing.State = string(jobs.Approved)
					seen[name] = existing
				}
			}
		}

		if len(run.Stages) > 0 {
			for _, stage := range run.Stages {
				if isContinuation {
					if stage.Name == "checkout" && seen["checkout"].State == "succeeded" {
						continue
					}
					if stage.State == runnerv1.StageSkipped && stage.Outcome == runnerv1.StageOutcomeResumed {
						continue
					}
					if stage.State == runnerv1.StageSkipped {
						if prev, ok := seen[stage.Name]; ok && (prev.State == "succeeded" || prev.State == string(jobs.Approved)) {
							continue
						}
					}
				}
				put(childStepView{
					Name:           stage.Name,
					State:          stage.State,
					DurationMillis: stage.DurationMillis,
					Error:          stage.Error,
				})
			}
		} else if isLast && len(started) > 0 {
			for sIdx, name := range started {
				if isContinuation && name == "checkout" && seen["checkout"].State == "succeeded" {
					continue
				}
				stepState := "unknown"
				if going {
					if sIdx == len(started)-1 {
						stepState = "running"
					} else {
						stepState = "succeeded"
					}
				}
				put(childStepView{Name: name, State: stepState})
			}
		}

		if isContinuation && isLast && going && len(run.Stages) == 0 {
			for name, existing := range seen {
				if existing.State == runnerv1.StageSkipped {
					existing.State = "pending"
					seen[name] = existing
				}
			}
		}
	}

	latestRun := group[len(group)-1]
	going := latestRun.Status == runs.Running || latestRun.Status == runs.Queued
	resumingAfterGate := child.State == jobs.Working && child.Gate != nil && child.Gate.Decision == jobs.Approved

	gateResolved := false
	for _, name := range order {
		existing := seen[name]
		if existing.State == runnerv1.StageWaiting {
			if child.State == jobs.Waiting {
				gateResolved = true
				continue
			}
			switch {
			case child.Gate != nil && child.Gate.Decision == jobs.Approved:
				existing.State = string(jobs.Approved)
				if resumingAfterGate {
					gateResolved = true
				}
			case child.Gate != nil && child.Gate.Decision == jobs.Denied:
				existing.State = string(jobs.Denied)
			case child.Gate != nil && child.Gate.Decision == jobs.TimedOut:
				existing.State = string(jobs.TimedOut)
			default:
				existing.State = "cancelled"
			}
			seen[name] = existing
		} else if gateResolved && existing.State == runnerv1.StageSkipped {
			existing.State = "pending"
			seen[name] = existing
		}
	}

	if held {
		if mergeStep, ok := seen["merge"]; ok && mergeStep.State == "succeeded" {
			mergeStep.State = "held"
			seen["merge"] = mergeStep
		}
	}

	planned := make(map[string]bool, len(pipeline))
	for _, step := range pipeline {
		planned[step.Name] = true
	}
	allInPipeline := true
	for _, name := range order {
		if !planned[name] {
			allInPipeline = false
			break
		}
	}

	if len(pipeline) == 0 || (len(order) > 0 && !allInPipeline) {
		steps := make([]childStepView, 0, len(order))
		for _, name := range order {
			steps = append(steps, seen[name])
		}
		return steps
	}

	unreached := runnerv1.StageSkipped
	if going || child.State == jobs.Waiting || resumingAfterGate {
		unreached = "pending"
	}
	steps := make([]childStepView, 0, len(pipeline))
	for _, step := range pipeline {
		if existing, ok := seen[step.Name]; ok {
			steps = append(steps, existing)
		} else {
			steps = append(steps, childStepView{Name: step.Name, State: unreached})
		}
	}
	return steps
}

// childJobs are the jobs the job started and those they started, each after
// the job that started it, without those the caller may not read.
func (s *Server) childJobs(ctx context.Context, parentID string) ([]*jidokav1.ChildJob, error) {
	children, err := s.linkedJobs(ctx, parentID)
	if err != nil {
		return nil, err
	}
	startedKeys := map[string]bool{}
	for _, child := range children {
		key, err := s.store.RequestKey(ctx, child.ID)
		if err != nil {
			return nil, err
		}
		startedKeys[key] = true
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
		requestKey, err := s.store.RequestKey(ctx, child.ID)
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
		waitsForChecks := isWaitingForCI(child)
		view := &jidokav1.ChildJob{
			Id:             child.ID,
			Pipeline:       child.Agent,
			State:          jobStateOf(child.State, anyRunning(history)),
			WaitsForChecks: waitsForChecks,
			Title:          child.Title,
			Runner:         runnerName,
			TriggerOrigin:  childTriggerOrigin(child, requestKey),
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
		held := child.State == jobs.PRReady && !waitsForChecks
		for _, step := range buildChildSteps(s.pipelineStepsForJob(ctx, child, history), child, history, startedSteps, held) {
			view.Steps = append(view.Steps, &jidokav1.ChildStep{Name: step.Name, State: stepState(step.State), Duration: millis(step.DurationMillis), Error: step.Error})
		}
		views = append(views, view)
	}
	s.addChecks(ctx, children, views)
	return views, nil
}

func effectiveRunsOnFrom(loaded *factory.Factory, job jobstore.Job) []string {
	var pipeline factory.Pipeline
	if loaded != nil {
		pipeline, _ = loaded.Pipeline(job.Agent)
	}
	return engine.EffectiveRunsOn(pipeline, job.RunsOn)
}

// While the job's latest run is queued or running, its factory is the one the
// run was queued with, so a reload does not change the pipeline drawn for it.
func (s *Server) factoryForJob(ctx context.Context, job jobstore.Job, history []runstore.Run) *factory.Factory {
	if s.engine != nil && job.State == jobs.Working && len(history) > 0 {
		if last := history[len(history)-1]; last.Status == runs.Queued || last.Status == runs.Running {
			return s.engine.FactoryForRun(ctx, last)
		}
	}
	return s.state().factory
}

// The UI draws a job's pipeline from these steps before its first run starts.
// A pipeline that is gone has none.
func (s *Server) pipelineStepsForJob(ctx context.Context, job jobstore.Job, history []runstore.Run) []stepView {
	return pipelineStepsFrom(s.factoryForJob(ctx, job, history), job.Agent, job.Override)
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

func pipelineStepIndex(pipeline factory.Pipeline, name string) int {
	for index, step := range pipeline.Steps {
		if step.Name == name {
			return index
		}
	}
	return -1
}

// truncateUTF8 cuts value to at most limit bytes without splitting a character.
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

func normalizeGateReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if !utf8.ValidString(reason) {
		reason = strings.TrimSpace(strings.ToValidUTF8(reason, ""))
	}
	reason = strings.ReplaceAll(reason, "\x00", "")
	return strings.TrimSpace(truncateUTF8(reason, maxGateReasonBytes))
}

func (s *Server) approveGate(ctx context.Context, id, by string, actsFor jobs.ActsFor, reason string) (jobstore.Job, error) {
	existing, err := s.writableJob(ctx, id, actsFor, "approve a gate")
	if err != nil {
		return jobstore.Job{}, err
	}
	if existing.State != jobs.Waiting {
		return jobstore.Job{}, jobs.ErrNotWaiting
	}
	gateStep := ""
	if existing.Gate != nil {
		gateStep = existing.Gate.Step
	}
	if gateStep == "" {
		return jobstore.Job{}, fmt.Errorf("%w: job %q has no active gate step", errGateUnresumable, existing.ID)
	}
	loaded := s.state().factory
	if loaded == nil {
		return jobstore.Job{}, fmt.Errorf("%w: pipeline %q is no longer in the factory; cancel this job instead", errGateUnresumable, existing.Agent)
	}
	pipeline, ok := loaded.Pipeline(existing.Agent)
	if !ok {
		return jobstore.Job{}, fmt.Errorf("%w: pipeline %q is no longer in the factory; cancel this job instead", errGateUnresumable, existing.Agent)
	}
	gateIdx := pipelineStepIndex(pipeline, gateStep)
	if gateIdx < 0 {
		return jobstore.Job{}, fmt.Errorf("%w: gate step %q is no longer in pipeline %q; cancel this job instead", errGateUnresumable, gateStep, existing.Agent)
	}
	if pipeline.Steps[gateIdx].Gate == nil {
		return jobstore.Job{}, fmt.Errorf("%w: step %q in pipeline %q is no longer a gate; cancel this job instead", errGateUnresumable, gateStep, existing.Agent)
	}
	if gateIdx+1 >= len(pipeline.Steps) {
		return jobstore.Job{}, fmt.Errorf("%w: gate step %q has no following step in pipeline %q; cancel this job instead", errGateUnresumable, gateStep, existing.Agent)
	}
	nextStep := pipeline.Steps[gateIdx+1].Name
	job, err := s.orchestrator.Signal(ctx, id, orchestrator.ApproveGate{By: by, ActsFor: actsFor, Reason: reason, NextStep: nextStep})
	if err != nil {
		return jobstore.Job{}, err
	}
	return job, nil
}

func (s *Server) denyGate(ctx context.Context, id, by string, actsFor jobs.ActsFor, reason string) (jobstore.Job, error) {
	if _, err := s.writableJob(ctx, id, actsFor, "deny a gate"); err != nil {
		return jobstore.Job{}, err
	}
	job, err := s.orchestrator.Signal(ctx, id, orchestrator.DenyGate{By: by, ActsFor: actsFor, Reason: reason})
	if err != nil {
		return jobstore.Job{}, err
	}
	return job, nil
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
