package factory

import (
	"maps"
	"slices"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// Touched names the candidate's pipelines that a change from live touches,
// sorted: the pipelines whose jobs could run differently, and so the ones an
// eval replays. A pipeline is touched when it is new or its resolved definition
// differs, when an agent one of its steps runs differs, or when a script one of
// its steps names differs. Any agent may read prompts/, skills/ and projects/,
// so a change there touches every pipeline with an agent step. A change to
// automations alone touches none.
func Touched(live, candidate *Factory) []string {
	shared := sharedFilesDiffer(live, candidate)
	var touched []string
	for name, pipeline := range candidate.Pipelines {
		before, ok := live.Pipelines[name]
		if !ok || !before.Equal(pipeline) || stepsTouched(live, candidate, pipeline, shared) {
			touched = append(touched, name)
		}
	}
	sort.Strings(touched)
	return touched
}

// sharedFilesDiffer reports whether a file every agent may read differs: a
// prompt, a skill's file or a project overlay's.
func sharedFilesDiffer(live, candidate *Factory) bool {
	for _, sources := range []map[string]string{live.Sources, candidate.Sources} {
		for path := range sources {
			directory, _, _ := strings.Cut(path, "/")
			if (directory == "prompts" || directory == "skills" || directory == "projects") && fileDiffers(live, candidate, path) {
				return true
			}
		}
	}
	return false
}

// stepsTouched reports whether a step of pipeline runs an agent or names a
// script that differs between live and candidate. Each side is asked which
// agents and scripts a step uses, since a script either side has can name an
// agent.
func stepsTouched(live, candidate *Factory, pipeline Pipeline, shared bool) bool {
	for _, step := range pipeline.Steps {
		if shared && len(candidate.stepResolvedAgents(step)) > 0 {
			return true
		}
		for _, side := range []*Factory{live, candidate} {
			for _, agent := range side.stepResolvedAgents(step) {
				if fileDiffers(live, candidate, "agents/"+agent.Name+".md") {
					return true
				}
			}
			for _, script := range side.StepScripts(step) {
				if fileDiffers(live, candidate, script.Path) {
					return true
				}
			}
		}
	}
	return false
}

// fileDiffers reports whether a factory file is in only one of live and
// candidate, or differs between them.
func fileDiffers(live, candidate *Factory, path string) bool {
	before, had := live.Sources[path]
	after, has := candidate.Sources[path]
	return had != has || before != after
}

// Equal reports whether two pipelines resolve to the same definition: every
// field their files set, after extends, and every step.
func (p Pipeline) Equal(other Pipeline) bool {
	return p.Name == other.Name &&
		p.Description == other.Description &&
		p.Extends == other.Extends &&
		p.Timeout == other.Timeout &&
		p.QueueTimeout == other.QueueTimeout &&
		p.Harness == other.Harness &&
		p.Model == other.Model &&
		slices.Equal(p.RunsOn, other.RunsOn) &&
		p.Isolation == other.Isolation &&
		maps.EqualFunc(p.Inputs, other.Inputs, inputsEqual) &&
		slices.EqualFunc(p.OnMerge, other.OnMerge, triggerSpecsEqual) &&
		retryEqual(p.Retry, other.Retry) &&
		pushGuardsEqual(p.PushGuard, other.PushGuard) &&
		p.MergeGateRun == other.MergeGateRun &&
		slices.EqualFunc(p.Steps, other.Steps, stepsEqual)
}

func inputsEqual(a, b Input) bool {
	return a.Description == b.Description && sameValue(a.Default, b.Default)
}

func triggerSpecsEqual(a, b TriggerSpec) bool {
	return a.Pipeline == b.Pipeline && maps.Equal(a.Vars, b.Vars)
}

func retryEqual(a, b Retry) bool {
	return retryPolicyEqual(a.RunnerLost, b.RunnerLost) && retryPolicyEqual(a.RunFailed, b.RunFailed) && retryPolicyEqual(a.ChecksFailed, b.ChecksFailed) &&
		retryPolicyEqual(a.ReviewRequested, b.ReviewRequested)
}

func retryPolicyEqual(a, b RetryPolicy) bool {
	return sameValue(a.Retries, b.Retries) && sameValue(a.Backoff, b.Backoff)
}

// pushGuardsEqual tells a list that is left out, which takes the default, from
// an empty one, which protects nothing.
func pushGuardsEqual(a, b PushGuard) bool {
	return (a.Protect == nil) == (b.Protect == nil) && slices.Equal(a.Protect, b.Protect) &&
		slices.Equal(a.Allow, b.Allow) &&
		sameValue(a.MaxFiles, b.MaxFiles) && sameValue(a.MaxBytes, b.MaxBytes) && sameValue(a.Scanner, b.Scanner)
}

func stepsEqual(a, b runnerv1.Step) bool {
	return a.Name == b.Name &&
		a.Run == b.Run &&
		sameValue(a.Gate, b.Gate) &&
		triggersEqual(a.Trigger, b.Trigger) &&
		a.TimeoutMillis == b.TimeoutMillis &&
		a.IdleTimeoutMillis == b.IdleTimeoutMillis &&
		a.Harness == b.Harness &&
		a.Model == b.Model
}

func triggersEqual(a, b *runnerv1.Trigger) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Pipeline == b.Pipeline && maps.Equal(a.Vars, b.Vars)
}

// sameValue reports whether two pointers are both nil or point at equal values.
func sameValue[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
