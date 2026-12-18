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
// nothing in it is trusted: each entry must name the parent's own repository or
// a project whose home that is, one of the step's pipelines and that
// pipeline's inputs, and there are at most the step's max. Whether whoever the
// parent acts for may write to each repository is asked as each job starts, as
// for every linked job. An entry's place in the file is in its source key, so a
// second delivery of the completion starts each one once.
func (e *Engine) linkedTriggers(ctx context.Context, fac *factory.Factory, parent jobstore.Job, run runstore.Run, declared *runnerv1.Trigger, reported runnerv1.TriggerRequest) ([]jobstore.Trigger, *refusedTrigger, error) {
	refuse := func(format string, args ...any) ([]jobstore.Trigger, *refusedTrigger, error) {
		return nil, &refusedTrigger{step: reported.Step, reason: fmt.Sprintf(format, args...)}, nil
	}
	if reported.Pipeline != "" || len(reported.Vars) > 0 {
		return refuse("step %s reads its jobs from %s, and reported pipeline %q instead", reported.Step, declared.From, reported.Pipeline)
	}
	if len(reported.Jobs) > declared.Max {
		return refuse("%s asks for %d linked jobs, and step %s allows at most %d", declared.From, len(reported.Jobs), reported.Step, declared.Max)
	}
	if len(reported.Jobs) == 0 {
		return nil, nil, nil
	}
	projects, err := e.homeProjectsOf(ctx, parent.Repo)
	if err != nil {
		return nil, nil, fmt.Errorf("read the projects of %s: %w", parent.Repo, err)
	}
	parentURL := e.jobURL(parent.ID)
	pending := make([]jobstore.Trigger, 0, len(reported.Jobs))
	for index, entry := range reported.Jobs {
		place := fmt.Sprintf("%s entry %d", declared.From, index+1)
		if err := entry.Validate(); err != nil {
			return refuse("%s: %v", place, err)
		}
		repo, ok := linkedRepo(parent.Repo, projects, entry.Repo)
		if !ok {
			return refuse("%s: %s is neither %s nor a project whose home repository it is", place, entry.Repo, parent.Repo)
		}
		name := entry.Pipeline
		if name == "" {
			name = declared.Pipelines[0]
		}
		if !slices.Contains(declared.Pipelines, name) {
			return refuse("%s: pipeline %q is not one step %s allows (%s)", place, name, reported.Step, strings.Join(declared.Pipelines, ", "))
		}
		target, ok := fac.Pipeline(name)
		if !ok {
			return refuse("%s: pipeline %q does not exist", place, name)
		}
		if _, reserved := entry.Vars[factory.ReservedInputRepo]; reserved {
			return refuse("%s: var %q is reserved", place, factory.ReservedInputRepo)
		}
		vars := buildChildVars(parent.Vars, target, entry.Vars)
		if _, err := target.ResolveVars(vars); err != nil {
			return refuse("%s: pipeline %q: %v", place, name, err)
		}
		pending = append(pending, jobstore.Trigger{
			SourceKey:   fmt.Sprintf("trigger:%s:%s:%d", run.ID, reported.Step, index),
			ParentJobID: parent.ID,
			Pipeline:    name,
			Repo:        repo,
			Title:       strings.TrimSpace(entry.Title),
			Prompt:      entry.Prompt,
			Vars:        maps.Clone(vars),
			SourceURL:   parentURL,
			CreatedBy:   jobstore.OriginTrigger,
			ActsFor:     parent.ActsFor,
		})
	}
	return pending, nil, nil
}

func (e *Engine) homeProjectsOf(ctx context.Context, repo string) ([]string, error) {
	if e.Projects == nil {
		return nil, nil
	}
	return e.Projects(ctx, repo)
}

// linkedRepo is the repository an entry names, as Jidoka stores it, when it is
// the parent's own or one of the projects whose home that is.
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
// failure at the trigger step: the run's report and gate no longer stand, and
// it keeps no checkpoint, since one would resume past the step. The job is not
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
