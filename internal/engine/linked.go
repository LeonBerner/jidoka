package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// refusedTrigger is a trigger step whose linked jobs the control plane will not
// start, and why. Then none of the run's linked jobs start, and the run fails at
// that step: half a change across repositories is worse than none.
type refusedTrigger struct {
	step, reason string
}

// linkedTriggers are the linked jobs a trigger step with from asked for, one
// for each entry of its file, or why none may start. A step wrote the file, so
// nothing in it is trusted. Each entry, and each one under it, must name these:
//   - the parent's own repository, or a project whose home that is
//   - one of the step's pipelines, and that pipeline's inputs
//
// There must be at most the step's max of them all. Whether whoever the parent
// acts for may write to each repository is asked as each job starts, as for
// every linked job. An entry's place in the file is in its source key, so a
// second delivery of the completion starts each one once. The entries under an
// entry go with its job, which starts them when its pull request opens or
// merges.
func (e *Engine) linkedTriggers(ctx context.Context, fac *factory.Factory, parent jobstore.Job, run runstore.Run, declared *runnerv1.Trigger, reported runnerv1.TriggerRequest) ([]jobstore.Trigger, *refusedTrigger, error) {
	if reported.Pipeline != "" || len(reported.Vars) > 0 {
		return nil, &refusedTrigger{step: reported.Step, reason: fmt.Sprintf("step %s reads its jobs from %s, and reported pipeline %q instead", reported.Step, declared.From, reported.Pipeline)}, nil
	}
	if count := runnerv1.CountLinkedJobs(reported.Jobs); count > declared.Max {
		return nil, &refusedTrigger{step: reported.Step, reason: fmt.Sprintf("%s asks for %d linked jobs, and step %s allows at most %d", declared.From, count, reported.Step, declared.Max)}, nil
	}
	if refused, err := e.changedSinceGate(ctx, fac, parent, run, reported); refused != nil || err != nil {
		return nil, refused, err
	}
	if len(reported.Jobs) == 0 {
		return nil, nil, nil
	}
	projects, err := e.homeProjectsOf(ctx, parent.Repo)
	if err != nil {
		return nil, nil, fmt.Errorf("read the projects of %s: %w", parent.Repo, err)
	}
	plan := linkedPlan{fac: fac, parent: parent, step: reported.Step, declared: declared, projects: projects}
	pending, reason := plan.check(reported.Jobs, declared.From+" entry")
	if reason != "" {
		return nil, &refusedTrigger{step: reported.Step, reason: reason}, nil
	}
	parentURL := e.jobURL(parent.ID)
	for index := range pending {
		trigger := &pending[index]
		trigger.SourceKey = fmt.Sprintf("trigger:%s:%s:%d", run.ID, reported.Step, index)
		trigger.ParentJobID, trigger.SourceURL = parent.ID, parentURL
		trigger.CreatedBy, trigger.ActsFor = jobstore.OriginTrigger, parent.ActsFor
		// Only the jobs that start later are checked again against the home.
		trigger.Home = ""
	}
	return pending, nil, nil
}

// linkedPlan checks the entries of a trigger step's file against the step and
// the parent's home.
type linkedPlan struct {
	fac      *factory.Factory
	parent   jobstore.Job
	step     string
	declared *runnerv1.Trigger
	projects []string
}

// check returns a trigger for each entry, each with the ones under it, or why
// one of them may not start. The triggers have no source key or parent yet.
func (p linkedPlan) check(entries []runnerv1.LinkedJob, place string) ([]jobstore.Trigger, string) {
	checked := make([]jobstore.Trigger, 0, len(entries))
	for index, entry := range entries {
		here := fmt.Sprintf("%s %d", place, index+1)
		if err := entry.Validate(); err != nil {
			return nil, fmt.Sprintf("%s: %v", here, err)
		}
		repo, ok := linkedRepo(p.parent.Repo, p.projects, entry.Repo)
		if !ok {
			return nil, fmt.Sprintf("%s: %s is neither %s nor a project whose home repository it is", here, entry.Repo, p.parent.Repo)
		}
		name := entry.Pipeline
		if name == "" {
			name = p.declared.Pipelines[0]
		}
		if !slices.Contains(p.declared.Pipelines, name) {
			return nil, fmt.Sprintf("%s: pipeline %q is not one step %s allows (%s)", here, name, p.step, strings.Join(p.declared.Pipelines, ", "))
		}
		target, ok := p.fac.Pipeline(name)
		if !ok {
			return nil, fmt.Sprintf("%s: pipeline %q does not exist", here, name)
		}
		if _, reserved := entry.Vars[factory.ReservedInputRepo]; reserved {
			return nil, fmt.Sprintf("%s: var %q is reserved", here, factory.ReservedInputRepo)
		}
		vars := buildChildVars(p.parent.Vars, target, entry.Vars)
		if _, err := target.ResolveVars(vars); err != nil {
			return nil, fmt.Sprintf("%s: pipeline %q: %v", here, name, err)
		}
		onPR, reason := p.check(entry.OnPR, here+" on_pr")
		if reason != "" {
			return nil, reason
		}
		onMerge, reason := p.check(entry.OnMerge, here+" on_merge")
		if reason != "" {
			return nil, reason
		}
		checked = append(checked, jobstore.Trigger{
			Pipeline: name,
			Repo:     repo,
			Title:    strings.TrimSpace(entry.Title),
			Prompt:   entry.Prompt,
			Vars:     maps.Clone(vars),
			Home:     p.parent.Repo,
			Later:    jobstore.Later{OnPR: onPR, OnMerge: onMerge},
		})
	}
	return checked, ""
}

// hasOnMerge says the job starts linked jobs when its pull request merges:
// its pipeline's on_merge rules, or the entries its plan listed under it.
func (e *Engine) hasOnMerge(job jobstore.Job) bool {
	if len(job.Later.OnMerge) > 0 {
		return true
	}
	fac := e.currentFactory()
	if fac == nil {
		return false
	}
	pipeline, ok := fac.Pipeline(job.Agent)
	return ok && len(pipeline.OnMerge) > 0
}

// resolveOnMerge are the linked jobs a job starts when its pull request merged
// at mergeSHA. First come those its pipeline's on_merge rules name, then those
// its plan listed under it.
func (e *Engine) resolveOnMerge(ctx context.Context, fac *factory.Factory, parent jobstore.Job, mergeSHA string) []jobstore.Trigger {
	if parent.State == jobs.Cancelled || fac == nil {
		return nil
	}
	sha := strings.TrimSpace(mergeSHA)
	var pending []jobstore.Trigger
	if parentPipeline, ok := fac.Pipeline(parent.Agent); ok && len(parentPipeline.OnMerge) > 0 {
		prompt := e.Store.Request(ctx, parent)
		parentURL := e.jobURL(parent.ID)
		for idx, spec := range parentPipeline.OnMerge {
			targetPipeline, ok := fac.Pipeline(spec.Pipeline)
			if !ok {
				fmt.Fprintf(e.Log, "jidoka: ignoring on_merge[%d] for job %s: target pipeline %q not found\n", idx, parent.ID, spec.Pipeline)
				continue
			}
			childVars := buildChildVars(parent.Vars, targetPipeline, spec.Vars)
			pending = append(pending, jobstore.Trigger{
				SourceKey:   fmt.Sprintf("on_merge:%s:%d:%s", parent.ID, idx, spec.Pipeline),
				ParentJobID: parent.ID,
				Pipeline:    spec.Pipeline,
				Repo:        parent.Repo,
				Prompt:      prompt,
				Vars:        childVars,
				MergeSHA:    sha,
				SourceURL:   parentURL,
				CreatedBy:   jobstore.OriginTrigger,
				ActsFor:     parent.ActsFor,
			})
		}
	}
	return append(pending, e.laterTriggers(ctx, fac, parent, &sha)...)
}

// laterTriggers are the linked jobs the plan that started job listed under it.
// They are those for when its pull request merged at *merged, or, with merged
// nil, those for when it opened. Days may pass between the plan and now. So
// each repository must still be the plan's home or one of its projects, and
// each pipeline must still exist. One that is not is left out and logged: the
// jobs beside it still start.
func (e *Engine) laterTriggers(ctx context.Context, fac *factory.Factory, job jobstore.Job, merged *string) []jobstore.Trigger {
	if fac == nil {
		return nil
	}
	entries, event := job.Later.OnPR, "on_pr"
	if merged != nil {
		entries, event = job.Later.OnMerge, "on_merge"
	}
	if len(entries) == 0 {
		return nil
	}
	projects := map[string][]string{}
	jobURL := e.jobURL(job.ID)
	pending := make([]jobstore.Trigger, 0, len(entries))
	for index, entry := range entries {
		home := entry.Home
		if home == "" {
			fmt.Fprintf(e.Log, "jidoka: job %s: %s %d: no plan's repository to check %s against\n", job.ID, event, index+1, entry.Repo)
			continue
		}
		if _, read := projects[home]; !read {
			listed, err := e.homeProjectsOf(ctx, home)
			if err != nil {
				fmt.Fprintf(e.Log, "jidoka: job %s starts no %s jobs: read the projects of %s: %v\n", job.ID, event, home, err)
				return nil
			}
			projects[home] = listed
		}
		if _, ok := linkedRepo(home, projects[home], entry.Repo); !ok {
			fmt.Fprintf(e.Log, "jidoka: job %s: %s %d: %s is no longer %s nor a project whose home repository it is\n", job.ID, event, index+1, entry.Repo, home)
			continue
		}
		if _, ok := fac.Pipeline(entry.Pipeline); !ok {
			fmt.Fprintf(e.Log, "jidoka: job %s: %s %d: pipeline %q no longer exists\n", job.ID, event, index+1, entry.Pipeline)
			continue
		}
		trigger := entry
		trigger.SourceKey = fmt.Sprintf("%s:%s:later:%d", event, job.ID, index)
		trigger.ParentJobID, trigger.SourceURL = job.ID, jobURL
		trigger.CreatedBy, trigger.ActsFor = jobstore.OriginTrigger, job.ActsFor
		trigger.Vars = maps.Clone(entry.Vars)
		if merged != nil {
			trigger.MergeSHA = *merged
		}
		pending = append(pending, trigger)
	}
	return pending
}

func (e *Engine) homeProjectsOf(ctx context.Context, repo string) ([]string, error) {
	if e.Projects == nil {
		return nil, nil
	}
	return e.Projects(ctx, repo)
}

// linkedRepo is the repository an entry names, as Jidoka stores it. It applies
// when the repository is the parent's own or one of the projects whose home
// that is.
func linkedRepo(parent string, projects []string, named string) (string, bool) {
	ref, err := forge.ParseRepo(named)
	if err != nil {
		return "", false
	}
	for _, each := range append([]string{parent}, projects...) {
		if strings.EqualFold(each, ref.String()) {
			return each, true
		}
	}
	return "", false
}

// refuseTriggers turns the end of a run whose linked jobs were refused into a
// failure at the trigger step. The run's report and gate no longer stand. The
// run keeps no checkpoint, since one would resume past the step. The job is not
// retried, because the same file would be refused again.
func refuseTriggers(refused refusedTrigger, completion *runnerv1.Completion) {
	completion.State = string(runs.Failed)
	completion.FailedStep = refused.step
	completion.Error = fmt.Sprintf("step %s: %s", refused.step, refused.reason)
	completion.Report = nil
	completion.GateStep, completion.GateDetails = "", ""
	completion.Checkpoint = nil
	completion.Triggers = nil
	for index := range completion.Stages {
		stage := &completion.Stages[index]
		if stage.Name == refused.step {
			stage.State, stage.Error = string(runs.Failed), refused.reason
		} else if stage.State == runnerv1.StageWaiting {
			stage.State = runnerv1.StageSkipped
		}
	}
}

// waitingGateStep is the gate a waiting run paused at, as its completion says.
func waitingGateStep(completion runnerv1.Completion) string {
	if completion.GateStep != "" {
		return completion.GateStep
	}
	if completion.Checkpoint != nil && completion.Checkpoint.FailedStep != "" {
		return completion.Checkpoint.FailedStep
	}
	for _, stage := range completion.Stages {
		if stage.State == runnerv1.StageWaiting {
			return stage.Name
		}
	}
	return ""
}
